package ai.pebble.android.ui.settings
import ai.pebble.android.R
import ai.pebble.android.data.HubException
import ai.pebble.android.data.OwnerAuthCredentials
import ai.pebble.android.data.OwnerAuthExecutionResult
import ai.pebble.android.data.OwnerAuthPromptHelper
import ai.pebble.android.data.OwnerAuthProtocol
import ai.pebble.android.data.OwnerAuthStrings
import ai.pebble.android.data.executeWithPlanAOwnerAuth
import ai.pebble.android.ui.theme.OwnerPinFallbackDialog
import kotlinx.coroutines.CancellationException
import android.net.Uri; import android.os.SystemClock; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.animation.AnimatedContent; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.animation.animateColorAsState; import androidx.compose.animation.core.animateFloatAsState; import androidx.compose.animation.expandVertically; import androidx.compose.animation.fadeIn; import androidx.compose.animation.fadeOut; import androidx.compose.animation.shrinkVertically; import androidx.compose.animation.togetherWith; import androidx.compose.foundation.background; import androidx.compose.foundation.clickable; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.ExperimentalLayoutApi; import androidx.compose.foundation.layout.FlowRow; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.Spacer; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.height; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.imePadding; import androidx.compose.foundation.layout.navigationBarsPadding; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.text.KeyboardOptions; import androidx.compose.foundation.text.selection.SelectionContainer; import androidx.compose.foundation.verticalScroll; import androidx.compose.material3.Button; import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.Checkbox; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.ExperimentalMaterial3Api; import androidx.compose.material3.FilledTonalButton; import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults; import androidx.compose.material3.Icon; import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.OutlinedTextField; import androidx.compose.material3.SegmentedButton; import androidx.compose.material3.SegmentedButtonDefaults; import androidx.compose.material3.SingleChoiceSegmentedButtonRow; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.material3.rememberModalBottomSheetState; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableLongStateOf; import androidx.compose.runtime.mutableStateMapOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.lifecycle.Lifecycle; import androidx.lifecycle.LifecycleEventObserver; import androidx.lifecycle.compose.LocalLifecycleOwner; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.draw.clip; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.contentDescription; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.input.KeyboardType; import androidx.compose.ui.text.input.PasswordVisualTransformation; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.VaultDedupMergeResponse; import ai.pebble.android.data.VaultDuplicateDetectedPayload; import ai.pebble.android.data.VaultExportRequest; import ai.pebble.android.data.VaultExportResult; import ai.pebble.android.data.VaultOTPCountdownAnchor; import ai.pebble.android.data.canSelectForManualMerge; import ai.pebble.android.data.containsIgnoreCaseAsciiFast; import ai.pebble.android.data.parseVaultDuplicateError
import ai.pebble.android.data.VaultBrowserAvailability
import ai.pebble.android.data.VaultBrowserImportRequest
import ai.pebble.android.data.VaultImportRequest; import ai.pebble.android.data.VaultImportResult; import ai.pebble.android.data.VaultInstallAgentResult; import ai.pebble.android.data.VaultItemSummary; import ai.pebble.android.data.VaultLocalBrowsersStatus; import ai.pebble.android.data.VaultRevealedItem; import ai.pebble.android.data.VaultUpsertInput; import ai.pebble.android.data.VaultAccessGate; import ai.pebble.android.data.VaultBiometricAuthHelper; import ai.pebble.android.data.VaultBiometricSessionCache; import ai.pebble.android.data.VaultBiometricToggleGuard; import ai.pebble.android.ui.desktop.PebbleMotion; import ai.pebble.android.ui.desktop.rememberPebbleReducedMotion; import ai.pebble.android.ui.nav.PebbleRouter; import ai.pebble.android.ui.theme.CardDivider; import ai.pebble.android.ui.theme.ConfirmItem; import ai.pebble.android.ui.theme.LoadingContent; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.PebbleSwitch; import ai.pebble.android.ui.theme.SectionCard; import ai.pebble.android.ui.theme.SectionHeader; import ai.pebble.android.ui.theme.StatusIndicator; import ai.pebble.android.ui.theme.StatusTextBanner; import ai.pebble.android.ui.theme.TagPill; import ai.pebble.android.ui.theme.copyToClipboard; import ai.pebble.android.ui.theme.pebbleFieldColors; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import kotlinx.coroutines.withContext
internal enum class VaultFilter(val raw: String, val labelKey: String) {
    ALL("all", "vaultFilterAll"),
    PERSONAL("personal_info", "vaultFilterPersonal"),
    SYSTEM("system_key", "vaultFilterSystem"),
    SSH("ssh_key", "vaultFilterSsh"),
    LOGIN("website_login", "vaultFilterLogin"),
    PASSKEY("passkey", "vaultFilterPasskey"),
}
internal fun filterVaultItems(items: List<VaultItemSummary>, filter: VaultFilter, query: String): List<VaultItemSummary> {
    val q = query.trim().lowercase()
    val hasQ = q.isNotEmpty()
    if (filter == VaultFilter.ALL && !hasQ) return items
    val out = ArrayList<VaultItemSummary>(items.size)
    for (item in items) {
        if (filter != VaultFilter.ALL && item.kind != filter.raw) continue
        if (hasQ) {
            val matched = containsIgnoreCaseAsciiFast(item.title, q) ||
                containsIgnoreCaseAsciiFast(item.subtitle, q) ||
                containsIgnoreCaseAsciiFast(item.username, q) ||
                containsIgnoreCaseAsciiFast(item.url, q) ||
                containsIgnoreCaseAsciiFast(item.sshHost, q) ||
                containsIgnoreCaseAsciiFast(item.targetNodeId, q) ||
                containsIgnoreCaseAsciiFast(item.sshFingerprint, q) ||
                containsIgnoreCaseAsciiFast(item.passkeyRpId, q) ||
                containsIgnoreCaseAsciiFast(item.passkeyRpName, q) ||
                containsIgnoreCaseAsciiFast(item.externalSource, q) ||
                item.hosts.any { containsIgnoreCaseAsciiFast(it, q) } ||
                item.envKeys.any { containsIgnoreCaseAsciiFast(it, q) } ||
                item.customFieldKeys.any { containsIgnoreCaseAsciiFast(it, q) }
            if (!matched) continue
        }
        out.add(item)
    }
    return out
}
private enum class VaultEditorCategory(val raw: String, val labelKey: String) {
    WEBSITE_LOGIN("website_login", "vaultKindWebsiteLogin"),
    PERSONAL_INFO("personal_info", "vaultKindPersonalInfo"),
    PASSKEY("passkey", "vaultKindPasskey"),
    SSH_KEY("ssh_key", "vaultKindSshKey"),
    API_ENV("api_env", "vaultKindApiEnv"),
    OS_PASSWORD("os_password", "vaultKindOsPassword"),
}
private data class VaultCustomFieldDraft(val id: Int, val key: String, val value: String)
private val VAULT_CUSTOM_FIELD_PRESET_KEYS = listOf(
    "vaultCustomFieldPresetFullName",
    "vaultCustomFieldPresetPhone",
    "vaultCustomFieldPresetEmail",
    "vaultCustomFieldPresetIdNumber",
    "vaultCustomFieldPresetBirthDate",
    "vaultCustomFieldPresetAddress",
)
internal fun parseVaultRecoveryCodes(text: String): List<String> {
    val n = text.length
    if (n == 0) return emptyList()
    val out = ArrayList<String>()
    var i = 0
    while (i < n) {
        var lineEnd = text.indexOf('\n', i)
        if (lineEnd < 0) lineEnd = n
        var s = i
        var e = if (lineEnd > i && text[lineEnd - 1] == '\r') lineEnd - 1 else lineEnd
        while (s < e && text[s].isWhitespace()) s += 1
        while (e > s && text[e - 1].isWhitespace()) e -= 1
        if (s < e) out.add(text.substring(s, e))
        i = lineEnd + 1
    }
    return out
}
internal fun parseVaultEnvText(text: String): Map<String, String> {
    val n = text.length
    if (n == 0) return emptyMap()
    val out = LinkedHashMap<String, String>()
    var i = 0
    while (i < n) {
        var lineEnd = text.indexOf('\n', i)
        if (lineEnd < 0) lineEnd = n
        var s = i
        var e = if (lineEnd > i && text[lineEnd - 1] == '\r') lineEnd - 1 else lineEnd
        while (s < e && text[s].isWhitespace()) s += 1
        while (e > s && text[e - 1].isWhitespace()) e -= 1
        if (s < e && text[s] != '#') {
            if (e - s >= 7 && text.regionMatches(s, "export ", 0, 7)) {
                s += 7
                while (s < e && text[s].isWhitespace()) s += 1
            }
            var eq = -1
            for (k in s until e) {
                if (text[k] == '=') {
                    eq = k
                    break
                }
            }
            if (eq > s) {
                var keyEnd = eq
                while (keyEnd > s && text[keyEnd - 1].isWhitespace()) keyEnd -= 1
                if (keyEnd > s) {
                    var valStart = eq + 1
                    var valEnd = e
                    while (valStart < valEnd && text[valStart].isWhitespace()) valStart += 1
                    while (valEnd > valStart && text[valEnd - 1].isWhitespace()) valEnd -= 1
                    if (valEnd - valStart >= 2) {
                        val first = text[valStart]
                        val last = text[valEnd - 1]
                        if ((first == '"' && last == '"') || (first == '\'' && last == '\'')) {
                            valStart += 1
                            valEnd -= 1
                        }
                    }
                    out[text.substring(s, keyEnd)] = if (valStart < valEnd) text.substring(valStart, valEnd) else ""
                }
            }
        }
        i = lineEnd + 1
    }
    return out
}
internal fun formatVaultEnvText(env: Map<String, String>?): String {
    if (env.isNullOrEmpty()) return ""
    val keys = ArrayList(env.keys)
    keys.sort()
    var est = 0
    for (i in keys.indices) {
        val k = keys[i]
        est += k.length + (env[k]?.length ?: 0) + 2
    }
    val sb = StringBuilder(est)
    for (i in keys.indices) {
        if (i > 0) sb.append('\n')
        val k = keys[i]
        sb.append(k).append('=').append(env[k].orEmpty())
    }
    return sb.toString()
}
@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class) @Composable
fun VaultSettingsTab(store: PebbleStore, router: PebbleRouter, onError: (String) -> Unit, onSaved: (String) -> Unit, onConfirm: (ConfirmItem) -> Unit) {
    val p = LocalPalette.current; val reducedMotion = rememberPebbleReducedMotion(); val context = LocalContext.current; val scope = rememberCoroutineScope(); val biometricToggleGuard = remember { VaultBiometricToggleGuard() }; var biometricAuthError by remember { mutableStateOf("") }; var filter by remember { mutableStateOf(VaultFilter.ALL) }; var query by remember { mutableStateOf("") }; val revealedMap = remember { mutableStateMapOf<String, VaultRevealedItem>() }; val otpAnchors = remember { mutableStateMapOf<String, VaultOTPCountdownAnchor>() }; var otpNowMs by remember { mutableLongStateOf(SystemClock.elapsedRealtime()) }; val refreshingOtpIds = remember { mutableStateMapOf<String, Boolean>() }; var advancingOtpId by remember { mutableStateOf<String?>(null) }; var revealingId by remember { mutableStateOf<String?>(null) }; var installingAgent by remember { mutableStateOf(false) }; var agentInstallInfo by remember { mutableStateOf<VaultInstallAgentResult?>(null) }; var showEditor by remember { mutableStateOf(false) }; var editingItem by remember { mutableStateOf<VaultItemSummary?>(null) }; var initialEditorCategory by remember { mutableStateOf(VaultEditorCategory.WEBSITE_LOGIN) }; var showImportSheet by remember { mutableStateOf(false) }; var showExportSheet by remember { mutableStateOf(false) }; var showSyncConflicts by remember { mutableStateOf(false) }; var showDedupWizard by remember { mutableStateOf(false) }; var selectMode by remember { mutableStateOf(false) }; var selectedIds by remember { mutableStateOf<List<String>>(emptyList()) }; var showManualMerge by remember { mutableStateOf(false) }; var pendingExportContent by remember { mutableStateOf<String?>(null) }; val saveExportLauncher = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("*/*")) { uri: Uri? -> val content = pendingExportContent; pendingExportContent = null; if (uri == null || content == null) return@rememberLauncherForActivityResult; scope.launch { runCatching { withContext(Dispatchers.IO) { context.contentResolver.openOutputStream(uri)?.bufferedWriter(Charsets.UTF_8)?.use { it.write(content) } } }.onSuccess { onError(""); onSaved(store.t("vaultExportedToast")) }.onFailure { err -> onError(err.message ?: store.t("vaultExportTitle")) } } }
    fun storeRevealedItem(rev: VaultRevealedItem, nowMs: Long = SystemClock.elapsedRealtime()) {
        revealedMap[rev.item.id] = rev
        if (rev.isTimeBasedOtp()) {
            val rem = rev.totpRemainingSec ?: rev.resolvedOtpPeriod()
            otpAnchors[rev.item.id] = VaultOTPCountdownAnchor(
                initialRemainingSec = rem,
                period = rev.resolvedOtpPeriod(),
                fetchedAtMs = nowMs,
            )
        } else {
            otpAnchors.remove(rev.item.id)
        }
        otpNowMs = nowMs
    }
    fun clearRevealedItem(id: String) {
        revealedMap.remove(id)
        otpAnchors.remove(id)
        refreshingOtpIds.remove(id)
        if (advancingOtpId == id) advancingOtpId = null
    }
    fun clearAllRevealedItems() {
        revealedMap.clear()
        otpAnchors.clear()
        refreshingOtpIds.clear()
        advancingOtpId = null
    }
    LaunchedEffect(store.activeServer?.id) {
        clearAllRevealedItems()
    }
    LaunchedEffect(store.isConnected, store.activeServer?.id, store.vaultRefreshSeq) { if (!store.isConnected || !store.supports("vault")) return@LaunchedEffect; runCatching { store.refreshVault(quiet = store.vaultItems.isNotEmpty()) }.onFailure { err -> onError(err.message ?: "") }; runCatching { store.refreshNodes() } }
    if (!store.isConnected) { SectionCard { Text(text = store.t("notConnectedHost"), color = p.mute, fontSize = PebbleFont.body, modifier = Modifier.padding(16.dp)) }; return }; if (!store.supports("vault")) { SectionCard { Text(text = store.t("vaultNotSupported"), color = p.mute, fontSize = PebbleFont.body, modifier = Modifier.padding(16.dp)) }; return }
    val lifecycleOwner = LocalLifecycleOwner.current
    val vaultAccessGate = remember {
        VaultAccessGate(
            lockEnabled = store.vaultBiometricLockEnabled,
            isSessionUnlocked = VaultBiometricSessionCache.isUnlocked(),
        )
    }
    var vaultGateTick by remember { mutableIntStateOf(0) }
    var isLifecycleResumed by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED))
    }
    LaunchedEffect(store.vaultBiometricLockEnabled) {
        vaultAccessGate.syncLockState(
            lockEnabled = store.vaultBiometricLockEnabled,
            isSessionUnlocked = VaultBiometricSessionCache.isUnlocked(),
        )
        vaultGateTick += 1
    }
    DisposableEffect(lifecycleOwner, store.vaultBiometricLockEnabled) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_RESUME -> {
                    isLifecycleResumed = true
                    vaultAccessGate.syncLockState(
                        lockEnabled = store.vaultBiometricLockEnabled,
                        isSessionUnlocked = VaultBiometricSessionCache.isUnlocked(),
                    )
                    vaultGateTick += 1
                }
                Lifecycle.Event.ON_STOP -> {
                    isLifecycleResumed = false
                    if (store.vaultBiometricLockEnabled && !vaultAccessGate.isAuthenticating) {
                        vaultAccessGate.handleAppBackgrounded()
                        clearAllRevealedItems()
                        vaultGateTick += 1
                    }
                }
                else -> Unit
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    val gateSnapshot = vaultGateTick
    val isVaultAccessLocked = remember(store.vaultBiometricLockEnabled, gateSnapshot) {
        store.vaultBiometricLockEnabled && !vaultAccessGate.isUnlocked
    }
    LaunchedEffect(store.vaultBiometricLockEnabled, isVaultAccessLocked, isLifecycleResumed) {
        if (!store.vaultBiometricLockEnabled || !isVaultAccessLocked || !isLifecycleResumed) return@LaunchedEffect
        vaultAccessGate.requestAutoUnlock(
            lockEnabled = store.vaultBiometricLockEnabled,
            isSessionUnlocked = VaultBiometricSessionCache.isUnlocked(),
            authenticate = { onSuccess, onErr ->
                VaultBiometricAuthHelper.authenticate(
                    context = context,
                    title = store.t("vaultBiometricLock"),
                    subtitle = store.t("vaultBiometricRevealReason"),
                    onSuccess = onSuccess,
                    onError = { err -> onErr(err.ifBlank { store.t("vaultBiometricRevealReason") }) },
                )
            },
            onStateChanged = { vaultGateTick += 1 },
        )
    }
    val hasRevealedTimeBasedOtp by remember {
        derivedStateOf { revealedMap.values.any { it.isTimeBasedOtp() } }
    }
    LaunchedEffect(hasRevealedTimeBasedOtp, store.isConnected, isVaultAccessLocked, isLifecycleResumed) {
        if (!hasRevealedTimeBasedOtp || !store.isConnected || isVaultAccessLocked || !isLifecycleResumed) {
            return@LaunchedEffect
        }
        while (true) {
            val now = SystemClock.elapsedRealtime()
            otpNowMs = now
            val dueIds = revealedMap.entries
                .filter { (id, rev) ->
                    rev.isTimeBasedOtp() &&
                        refreshingOtpIds[id] != true &&
                        (otpAnchors[id]?.needsRefresh(now) ?: true)
                }
                .map { it.key }
            for (id in dueIds) {
                refreshingOtpIds[id] = true
                launch {
                    try {
                        val res = store.fetchVaultOTP(itemId = id, advanceCounter = false)
                        val current = revealedMap[id]
                        if (current != null) {
                            val doneAt = SystemClock.elapsedRealtime()
                            val updated = current.applyingOTPResult(res, advancedCounter = false)
                            revealedMap[id] = updated
                            val rem = res.remainingSec ?: updated.resolvedOtpPeriod()
                            otpAnchors[id] = VaultOTPCountdownAnchor(
                                initialRemainingSec = rem,
                                period = res.period ?: updated.resolvedOtpPeriod(),
                                fetchedAtMs = doneAt,
                                retryAfterMs = if (rem <= 0) doneAt + 1_000L else null,
                            )
                            otpNowMs = doneAt
                        }
                    } catch (_: Throwable) {
                        if (revealedMap.containsKey(id)) {
                            val failAt = SystemClock.elapsedRealtime()
                            val period = otpAnchors[id]?.safePeriod ?: revealedMap[id]?.resolvedOtpPeriod() ?: 30
                            otpAnchors[id] = VaultOTPCountdownAnchor(
                                initialRemainingSec = 0,
                                period = period,
                                fetchedAtMs = failAt,
                                retryAfterMs = failAt + 2_000L,
                            )
                        }
                    } finally {
                        refreshingOtpIds.remove(id)
                    }
                }
            }
            delay(1000L)
        }
    }
    if (isVaultAccessLocked) {
        SectionCard {
            Column(modifier = Modifier.fillMaxWidth().padding(24.dp), horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(text = store.t("vaultBiometricLock"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold)
                Text(text = store.t("vaultBiometricRevealReason"), color = p.mute, fontSize = PebbleFont.caption)
                if (vaultAccessGate.authError.isNotBlank()) {
                    Text(text = vaultAccessGate.authError, color = p.danger, fontSize = PebbleFont.caption)
                }
                Button(
                    enabled = !vaultAccessGate.isAuthenticating,
                    onClick = {
                        vaultAccessGate.requestManualUnlock(
                            lockEnabled = store.vaultBiometricLockEnabled,
                            isSessionUnlocked = VaultBiometricSessionCache.isUnlocked(),
                            authenticate = { onSuccess, onErr ->
                                VaultBiometricAuthHelper.authenticate(
                                    context = context,
                                    title = store.t("vaultBiometricLock"),
                                    subtitle = store.t("vaultBiometricRevealReason"),
                                    onSuccess = onSuccess,
                                    onError = { err -> onErr(err.ifBlank { store.t("vaultBiometricRevealReason") }) },
                                )
                            },
                            onStateChanged = { vaultGateTick += 1 },
                        )
                    },
                ) {
                    Text(if (vaultAccessGate.hasAttemptedVerification) store.t("retry") else store.t("vaultUnlockAction"))
                }
            }
        }
        return
    }
    val filteredItems = remember(store.vaultItems, filter, query) { filterVaultItems(store.vaultItems, filter, query) }
    LaunchedEffect(store.vaultItems) {
        if (selectedIds.isNotEmpty()) {
            val valid = store.vaultItems.mapTo(HashSet()) { it.id }
            val next = selectedIds.filter { it in valid }
            if (next.size != selectedIds.size) selectedIds = next
        }
    }
    val selectedItems = remember(store.vaultItems, selectedIds) {
        if (selectedIds.isEmpty()) emptyList()
        else {
            val byId = store.vaultItems.associateBy { it.id }
            selectedIds.mapNotNull { byId[it] }
        }
    }
    val selectedIdSet = remember(selectedIds) { selectedIds.toSet() }
    fun toggleSelectItem(item: VaultItemSummary) {
        selectedIds = if (item.id in selectedIdSet) {
            selectedIds.filterNot { it == item.id }
        } else {
            val check = canSelectForManualMerge(item, selectedItems, store.vaultProtectedItemIds)
            if (!check.allowed) selectedIds else selectedIds + item.id
        }
    }
    fun notifyMergeToast(res: VaultDedupMergeResponse) {
        val key = if (res.sshConfigSynced) "vaultDedupMergeSuccessSshToast" else "vaultDedupMergeSuccessToast"
        onError("")
        onSaved(
            store.t(
                key,
                mapOf(
                    "groups" to res.mergedGroups,
                    "removed" to res.eliminatedItems,
                    "refs" to res.refMigrations.totalRefs,
                ),
            ),
        )
    }
    fun categoryLabel(item: VaultItemSummary): String = when (item.kind) {
        "ssh_key" -> store.t("vaultKindSshKey")
        "website_login" -> store.t("vaultKindWebsiteLogin")
        "passkey" -> store.t("vaultKindPasskey")
        "personal_info" -> store.t("vaultKindPersonalInfo")
        else -> if (item.subkind == "os_password") store.t("vaultKindOsPassword") else store.t("vaultKindApiEnv")
    }
    fun copyValue(text: String) { if (text.isEmpty()) return; copyToClipboard(context, text); onError(""); onSaved(store.t("copied")) }
    fun handleAdvanceHotp(item: VaultItemSummary) {
        if (advancingOtpId == item.id) return
        advancingOtpId = item.id
        scope.launch {
            try {
                val res = store.fetchVaultOTP(itemId = item.id, advanceCounter = true)
                revealedMap[item.id]?.let { current ->
                    revealedMap[item.id] = current.applyingOTPResult(res, advancedCounter = true)
                }
                onError("")
                runCatching { store.refreshVault(quiet = true) }
            } catch (err: Throwable) {
                onError(err.message ?: "")
            } finally {
                if (advancingOtpId == item.id) {
                    advancingOtpId = null
                }
            }
        }
    }
    val subTabs = remember(store.langRevision) { emptyList<Pair<String, String>>() }
    SettingsScopeHint(store.t("scopeHintGlobal"))
    Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
        SectionCard {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit; Text(text = store.t("vaultTitle"), color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold); Spacer(Modifier.weight(1f)); Text(text = store.t("vaultCount", mapOf("n" to store.vaultItems.size)), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium) }
                val pendingSyncConflictCount = maxOf(store.vaultSyncConflicts.size, store.vaultStatus?.pendingConflictCount ?: 0)
                if (pendingSyncConflictCount > 0) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .background(p.s1)
                            .padding(12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(
                                text = store.t("vaultSyncConflictsBannerTitle", mapOf("n" to pendingSyncConflictCount)),
                                color = p.busyInk,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                            )
                            Text(
                                text = store.t("vaultSyncConflictsBannerDesc"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                            )
                        }
                        Button(
                            onClick = { showSyncConflicts = true },
                            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                        ) {
                            Text(store.t("vaultSyncConflictsReviewBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                        }
                    }
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = {
                            editingItem = null
                            initialEditorCategory = when (filter) {
                                VaultFilter.SSH -> VaultEditorCategory.SSH_KEY
                                VaultFilter.SYSTEM -> VaultEditorCategory.API_ENV
                                VaultFilter.PASSKEY -> VaultEditorCategory.PASSKEY
                                VaultFilter.PERSONAL -> VaultEditorCategory.PERSONAL_INFO
                                else -> VaultEditorCategory.WEBSITE_LOGIN
                            }
                            showEditor = true
                        },
                        colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                    ) { Unit; Icon(painter = painterResource(PebbleIcons.Add), contentDescription = null, modifier = Modifier.size(16.dp)); Spacer(Modifier.size(4.dp)); Text(store.t("vaultAdd"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
                    FilledTonalButton(
                        onClick = { showDedupWizard = true },
                        enabled = store.vaultItems.size >= 2,
                    ) { Text(store.t("vaultDedupFindBtn"), fontSize = PebbleFont.secondary) }
                    if (selectMode) {
                        Button(
                            onClick = { selectMode = false; selectedIds = emptyList() },
                            colors = ButtonDefaults.buttonColors(containerColor = p.sel, contentColor = p.text),
                        ) { Text(store.t("vaultDedupSelectDoneBtn"), fontSize = PebbleFont.secondary) }
                    } else {
                        FilledTonalButton(
                            onClick = { selectMode = true },
                            enabled = store.vaultItems.size >= 2,
                        ) { Text(store.t("vaultDedupSelectBtn"), fontSize = PebbleFont.secondary) }
                    }
                    FilledTonalButton(onClick = { showImportSheet = true }) { Text(store.t("vaultImport"), fontSize = PebbleFont.secondary) }
                    FilledTonalButton(
                        onClick = {
                            VaultBiometricAuthHelper.authenticateIfNeeded(
                                context = context,
                                requireLock = store.vaultBiometricLockEnabled,
                                title = store.t("vaultBiometricLock"),
                                subtitle = store.t("vaultBiometricRevealReason"),
                                onSuccess = {
                                    biometricAuthError = ""
                                    showExportSheet = true
                                },
                                onError = { errMsg ->
                                    biometricAuthError = errMsg.ifBlank { store.t("vaultBiometricCancelled") }
                                },
                            )
                        },
                        enabled = store.vaultItems.isNotEmpty(),
                    ) { Text(store.t("vaultExport"), fontSize = PebbleFont.secondary) }
                    OutlinedButton(
                        onClick = {
                            scope.launch {
                                runCatching { store.refreshVault(quiet = false) }
                                    .onFailure { onError(it.message ?: "") }
                            }
                        },
                        enabled = !store.vaultLoading,
                    ) { Unit; LoadingContent(loading = store.vaultLoading, color = p.text) { Text(store.t("refresh"), fontSize = PebbleFont.secondary, color = p.text) } }
                }
                if (selectMode) {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PebbleDimens.rowShape)
                            .background(p.s1)
                            .padding(12.dp),
                        verticalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("vaultDedupSelectedCount", mapOf("n" to selectedIds.size)),
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                        Text(
                            text = store.t("vaultDedupSelectHint"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Button(
                                onClick = { showManualMerge = true },
                                enabled = selectedItems.size >= 2,
                                colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                            ) {
                                Text(
                                    text = store.t("vaultDedupMergeSelectedBtn", mapOf("n" to selectedItems.size)),
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                            TextButton(onClick = { selectMode = false; selectedIds = emptyList() }) {
                                Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }
                val filterEntries = VaultFilter.entries
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    filterEntries.forEach { tab ->
                        FilterChip(
                            selected = filter == tab,
                            onClick = { filter = tab },
                            label = { Text(text = store.t(tab.labelKey), fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            colors = FilterChipDefaults.filterChipColors(selectedContainerColor = p.sel, selectedLabelColor = p.text, labelColor = p.text2),
                        )
                    }
                }
                OutlinedTextField(value = query, onValueChange = { query = it }, singleLine = true, placeholder = { Text(store.t("vaultSearchPh"), color = p.mute, fontSize = PebbleFont.secondary) }, leadingIcon = { Icon(painter = painterResource(PebbleIcons.Search), contentDescription = null, tint = p.mute, modifier = Modifier.size(18.dp)) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), shape = PebbleDimens.rowShape, colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            }
        }
        Text(text = store.t("vaultDesc"), color = p.mute, fontSize = PebbleFont.caption, lineHeight = PebbleFont.caption * 1.4f, modifier = Modifier.padding(horizontal = 14.dp))
        SectionCard {
            when {
                store.vaultLoading && store.vaultItems.isEmpty() -> { Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier.padding(16.dp)) }; store.vaultItems.isEmpty() -> { Column(modifier = Modifier .fillMaxWidth() .padding(16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) { Unit; Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Icon(painter = painterResource(PebbleIcons.VpnKey), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)); Text(text = store.t("vaultEmptyTitle"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold) }; Text(text = store.t("vaultEmptyDesc"), color = p.mute, fontSize = PebbleFont.caption, lineHeight = PebbleFont.caption * 1.4f) } }
                filteredItems.isEmpty() -> { Text(text = store.t("vaultEmptyFiltered"), color = p.mute, fontSize = PebbleFont.secondary, modifier = Modifier.padding(16.dp)) }
                else -> {
                    Column {
                        filteredItems.forEachIndexed { idx, item -> if (idx > 0) CardDivider()
                            val revealed = revealedMap[item.id]
                            val isProtected = !store.vaultProtectedItemIds[item.id].isNullOrBlank()
                            val refCount = store.vaultBoundRefCounts[item.id] ?: 0
                            val isChecked = item.id in selectedIdSet
                            val selCheck = if (selectMode) {
                                canSelectForManualMerge(item, selectedItems, store.vaultProtectedItemIds)
                            } else {
                                null
                            }
                            val metaText = remember(item, refCount, store.langRevision) {
                                buildList {
                                    add(categoryLabel(item))
                                    if (item.kind == "passkey") {
                                        item.passkeyRpId?.takeIf { it.isNotBlank() }?.let(::add)
                                        item.username?.takeIf { it.isNotBlank() }?.let(::add)
                                        item.passkeySignCount?.let { add(store.t("vaultPasskeySignCount", mapOf("count" to it))) }
                                    }
                                    if (item.hasTotp) {
                                        val otpBadge = when (item.otpType?.lowercase()) {
                                            "hotp" -> "HOTP"
                                            "steam" -> "Steam"
                                            else -> store.t("vaultBadgeTotp")
                                        }
                                        add(otpBadge)
                                    }
                                    if (item.hasRecoveryCodes) add(store.t("vaultBadgeRecovery"))
                                    item.externalSource?.takeIf { it.isNotBlank() }?.let(::add)
                                    if (item.kind != "passkey") {
                                        item.subtitle?.takeIf { it.isNotBlank() }?.let(::add)
                                    }
                                    if (refCount > 0) add(store.t("vaultBoundRefsCount", mapOf("n" to refCount)))
                                    item.targetNodeId?.takeIf { it.isNotBlank() }?.let(::add)
                                    item.lastUsedBy?.takeIf { it.isNotBlank() }?.let { add(store.t("vaultLastUsed", mapOf("actor" to it))) }
                                }.joinToString(" · ")
                            }
                            Column(modifier = Modifier .fillMaxWidth() .padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
                                    if (selectMode) {
                                        val selectAria = store.t("vaultDedupSelectItemAria", mapOf("title" to item.title))
                                        Checkbox(
                                            checked = isChecked,
                                            onCheckedChange = { toggleSelectItem(item) },
                                            enabled = isChecked || (selCheck?.allowed != false),
                                            modifier = Modifier.semantics { contentDescription = selectAria },
                                        )
                                    }
                                    Text(text = item.title, color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                    if (isProtected) {
                                        TagPill(text = store.t("vaultSystemManagedBadge"), bg = p.quotaWarn, fg = p.quotaWarnInk)
                                    }
                                    StatusIndicator(text = store.t(if (item.autoApprove) "vaultBadgeAuto" else "vaultBadgeConfirm"), color = if (item.autoApprove) p.sageInk else p.mute, showDot = item.autoApprove)
                                }
                                if (selectMode && !isChecked && selCheck != null && !selCheck.allowed) {
                                    Text(
                                        text = store.t(if (selCheck.reason == "protected_conflict") "vaultDedupProtectedConflictDisabled" else "vaultDedupCrossKindDisabled"),
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                    )
                                }
                                Text(text = metaText, color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                    if (item.kind == "ssh_key" && !item.sshPublicKey.isNullOrBlank()) { OutlinedButton(onClick = { copyValue(item.sshPublicKey) }, contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("vaultCopyPub"), fontSize = PebbleFont.caption, color = p.text) } }
                                    OutlinedButton(
                                        onClick = {
                                            if (revealed != null) { clearRevealedItem(item.id) } else {
                                                VaultBiometricAuthHelper.authenticateIfNeeded(
                                                    context = context,
                                                    requireLock = store.vaultBiometricLockEnabled,
                                                    title = store.t("vaultBiometricLock"),
                                                    subtitle = store.t("vaultBiometricRevealReason"),
                                                    onSuccess = {
                                                        biometricAuthError = ""
                                                        revealingId = item.id
                                                        scope.launch {
                                                            runCatching { store.revealVaultItem(item.id) }
                                                                .onSuccess { storeRevealedItem(it) }
                                                                .onFailure { onError(it.message ?: "") }
                                                            revealingId = null
                                                        }
                                                    },
                                                    onError = { errMsg ->
                                                        biometricAuthError = errMsg.ifBlank { store.t("vaultBiometricCancelled") }
                                                    },
                                                )
                                            }
                                        },
                                        enabled = revealingId != item.id,
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) { Text(text = store.t(if (revealed != null) "vaultHide" else "vaultReveal"), fontSize = PebbleFont.caption, color = p.text) }
                                    OutlinedButton(onClick = { editingItem = item; showEditor = true }, contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp)) { Text(store.t("vaultActionEdit"), fontSize = PebbleFont.caption, color = p.text) }
                                    OutlinedButton(
                                        onClick = {
                                            onConfirm(
                                                ConfirmItem(
                                                    title = store.t("vaultDeleteConfirmTitle"),
                                                    message = store.t("vaultDeleteConfirmBody", mapOf("title" to item.title)),
                                                    destructive = true,
                                                    onConfirm = {
                                                        scope.launch {
                                                            runCatching { store.deleteVaultItem(item.id) }
                                                                .onSuccess { clearRevealedItem(item.id); onError(""); onSaved(store.t("vaultDeletedToast")) }
                                                                .onFailure { onError(it.message ?: "") }
                                                        }
                                                    },
                                                ),
                                            )
                                        },
                                        contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                    ) { Text(store.t("vaultActionDelete"), fontSize = PebbleFont.caption, color = p.danger) }
                                }
                                AnimatedVisibility(
                                    visible = revealed != null,
                                    enter = expandVertically(PebbleMotion.viewTween(reducedMotion)) + fadeIn(PebbleMotion.viewTween(reducedMotion)),
                                    exit = shrinkVertically(PebbleMotion.fastTween(reducedMotion)) + fadeOut(PebbleMotion.fastTween(reducedMotion)),
                                ) {
                                    if (revealed != null) {
                                        VaultRevealedCard(
                                            store = store,
                                            revealed = revealed,
                                            otpAnchor = otpAnchors[item.id],
                                            otpNowMs = otpNowMs,
                                            isRefreshingOtp = refreshingOtpIds[item.id] == true,
                                            isAdvancingHotp = advancingOtpId == item.id,
                                            onAdvanceHotp = { handleAdvanceHotp(item) },
                                            onCopy = ::copyValue,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        SectionCard {
            Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { router.requestSelectSettingsTab(SettingsTab.LOCAL) }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("vaultBiometricMovedHint"), color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f))
                    Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
                }
                CardDivider()
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .clip(PebbleDimens.rowShape)
                        .clickable { router.openDeviceHost("__self__", DevicesHostSubTab.MAINTENANCE) }
                        .padding(vertical = 6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(text = store.t("vaultBridgeMovedHint"), color = p.text2, fontSize = PebbleFont.caption, modifier = Modifier.weight(1f))
                    Icon(painter = painterResource(PebbleIcons.ChevronRight), contentDescription = null, tint = p.mute, modifier = Modifier.size(16.dp))
                }
                if (biometricAuthError.isNotBlank()) {
                    Text(text = biometricAuthError, color = p.danger, fontSize = PebbleFont.caption)
                }
            }
        }
    }
    if (showEditor) {
        VaultEditorBottomSheet(
            store = store,
            initialCategory = initialEditorCategory,
            editingItem = editingItem,
            onDismiss = { showEditor = false },
            onSavedItem = { savedItem, toastMsg -> showEditor = false
                clearRevealedItem(savedItem.id); onError(""); onSaved(toastMsg)
                if (editingItem == null && savedItem.kind == "ssh_key" && !savedItem.sshPublicKey.isNullOrBlank()) {
                    scope.launch {
                        runCatching { store.revealVaultItem(savedItem.id) }
                            .onSuccess { storeRevealedItem(it) }
                    }
                }
            },
        )
    }
    if (showSyncConflicts) {
        VaultSyncConflictsSheet(
            store = store,
            initialConflicts = store.vaultSyncConflicts,
            onDismiss = { showSyncConflicts = false },
            onResolvedToast = { msg -> onError(""); onSaved(msg) },
        )
    }
    if (showDedupWizard) {
        VaultDedupWizardSheet(
            store = store,
            items = store.vaultItems,
            protectedItemIds = store.vaultProtectedItemIds,
            boundRefCounts = store.vaultBoundRefCounts,
            onDismiss = { showDedupWizard = false },
            onToast = { msg -> onError(""); onSaved(msg) },
            onMutated = {
                clearAllRevealedItems()
                scope.launch { runCatching { store.refreshVault(quiet = true) } }
            },
        )
    }
    if (showManualMerge && selectedItems.size >= 2) {
        VaultMergeCompareSheet(
            store = store,
            items = selectedItems,
            protectedItemIds = store.vaultProtectedItemIds,
            boundRefCounts = store.vaultBoundRefCounts,
            onDismiss = { showManualMerge = false },
            onMerged = { res ->
                showManualMerge = false
                selectMode = false
                selectedIds = emptyList()
                clearAllRevealedItems()
                notifyMergeToast(res)
            },
        )
    }
    if (showImportSheet) {
        VaultImportBottomSheet(store = store, onDismiss = { showImportSheet = false }, onImported = { res -> showImportSheet = false; onError(""); onSaved(store.t("vaultImportSuccess", mapOf("added" to res.added, "updated" to res.updated, "skipped" to res.skipped))) })
    }
    if (showExportSheet) {
        VaultExportBottomSheet(store = store, onDismiss = { showExportSheet = false }, onExportReady = { res -> showExportSheet = false; pendingExportContent = res.content; saveExportLauncher.launch(res.filename.ifBlank { "backup.pebble-vault" }) })
    }
}
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun VaultRevealedCard(
    store: PebbleStore,
    revealed: VaultRevealedItem,
    otpAnchor: VaultOTPCountdownAnchor?,
    otpNowMs: Long,
    isRefreshingOtp: Boolean,
    isAdvancingHotp: Boolean,
    onAdvanceHotp: () -> Unit,
    onCopy: (String) -> Unit,
) {
    val p = LocalPalette.current
    Column(modifier = Modifier .fillMaxWidth() .clip(PebbleDimens.rowShape) .background(p.s1) .padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { Unit;
        revealed.totpCode?.takeIf { it.isNotBlank() }?.let { code ->
            VaultOtpRow(
                store = store,
                revealed = revealed,
                code = code,
                otpAnchor = otpAnchor,
                otpNowMs = otpNowMs,
                isRefreshingOtp = isRefreshingOtp,
                isAdvancingHotp = isAdvancingHotp,
                onAdvanceHotp = onAdvanceHotp,
                onCopy = { onCopy(code) },
            )
        }
        revealed.secret.password?.takeIf { it.isNotEmpty() }?.let { pw -> VaultSecretRow(label = store.t("vaultFieldPassword"), value = pw, copyTitle = store.t("copy"), onCopy = { onCopy(pw) }) }
        revealed.secret.recoveryCodes?.takeIf { it.isNotEmpty() }?.let { codes -> VaultSecretRow(label = store.t("vaultRecoveryCodesLabel", mapOf("count" to codes.size)), value = codes.joinToString(", "), copyTitle = store.t("copy"), onCopy = { onCopy(codes.joinToString("\n")) }) }
        revealed.item.passkeyRpId?.takeIf { it.isNotBlank() }?.let { rpId -> VaultSecretRow(label = store.t("vaultFieldPasskeyRpId"), value = rpId, copyTitle = store.t("copy"), onCopy = { onCopy(rpId) }) }
        revealed.item.passkeyCredentialId?.takeIf { it.isNotBlank() }?.let { credId -> VaultSecretRow(label = store.t("vaultPasskeyCredentialId"), value = credId, copyTitle = store.t("copy"), onCopy = { onCopy(credId) }) }
        revealed.secret.passkeyPrivateKey?.takeIf { it.isNotBlank() }?.let { pk -> val preview = remember(pk) { pk.lineSequence().take(2).joinToString(" ") + "…" }; VaultSecretRow(label = store.t("vaultFieldPasskeyPrivateKey"), value = preview, copyTitle = store.t("copy"), onCopy = { onCopy(pk) }) }
        revealed.secret.env?.takeIf { it.isNotEmpty() }?.let { env -> val sortedKeys = remember(env) { env.keys.sorted() }; sortedKeys.forEach { key -> val v = env[key].orEmpty(); VaultSecretRow(label = key, value = v, copyTitle = store.t("copy"), onCopy = { onCopy(v) }) } }
        revealed.secret.customFields?.takeIf { it.isNotEmpty() }?.let { fields -> val sortedKeys = remember(fields) { fields.keys.sorted() }; sortedKeys.forEach { key -> val v = fields[key].orEmpty(); VaultSecretRow(label = key, value = v, copyTitle = store.t("copy"), onCopy = { onCopy(v) }) } }
        revealed.item.sshPublicKey?.takeIf { it.isNotBlank() }?.let { pub -> VaultSecretRow(label = store.t("vaultPublicKey"), value = pub, copyTitle = store.t("copy"), onCopy = { onCopy(pub) }) }
        revealed.secret.privateKey?.takeIf { it.isNotBlank() }?.let { priv -> val preview = remember(priv) { priv.lineSequence().take(2).joinToString(" ") + "…" }; VaultSecretRow(label = store.t("vaultPrivateKey"), value = preview, copyTitle = store.t("copy"), onCopy = { onCopy(priv) }) }
        revealed.secret.note?.takeIf { it.isNotBlank() }?.let { note -> Text(text = note, color = p.text2, fontSize = PebbleFont.caption) }
    }
}
@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun VaultOtpRow(
    store: PebbleStore,
    revealed: VaultRevealedItem,
    code: String,
    otpAnchor: VaultOTPCountdownAnchor?,
    otpNowMs: Long,
    isRefreshingOtp: Boolean,
    isAdvancingHotp: Boolean,
    onAdvanceHotp: () -> Unit,
    onCopy: () -> Unit,
) {
    val p = LocalPalette.current
    val reducedMotion = rememberPebbleReducedMotion()
    var copied by remember(code) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1400L)
            copied = false
        }
    }
    val copyColor by animateColorAsState(
        targetValue = if (copied) p.sageInk else p.text,
        animationSpec = PebbleMotion.fastTween(reducedMotion),
        label = "vault_otp_copy_color",
    )
    val activeOtpType = revealed.normalizedOtpType()
    if (activeOtpType == "hotp") {
        val label = store.t("vaultOtpHotpLabel", mapOf("counter" to revealed.resolvedOtpCounter()))
        Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = label,
                    color = p.mute,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    style = TextStyle(fontFeatureSettings = "tnum"),
                )
                AnimatedContent(
                    targetState = code,
                    transitionSpec = {
                        fadeIn(PebbleMotion.viewTween(reducedMotion)) togetherWith fadeOut(PebbleMotion.fastTween(reducedMotion))
                    },
                    label = "vault_hotp_code",
                ) { currentCode ->
                    SelectionContainer {
                        Text(
                            text = currentCode,
                            color = p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.SemiBold,
                            fontFamily = MonoFont,
                            style = TextStyle(fontFeatureSettings = "tnum"),
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                OutlinedButton(
                    onClick = onAdvanceHotp,
                    enabled = !isAdvancingHotp,
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                ) {
                    LoadingContent(loading = isAdvancingHotp, color = p.text) {
                        Text(store.t("vaultOtpNextBtn"), fontSize = PebbleFont.caption, color = p.text)
                    }
                }
                TextButton(onClick = { onCopy(); copied = true }) {
                    Text(store.t("vaultCopyTotp"), fontSize = PebbleFont.caption, color = copyColor)
                }
            }
        }
    } else {
        val remainingSec = otpAnchor?.remainingSeconds(otpNowMs) ?: (revealed.totpRemainingSec ?: 0)
        val rawProgress = otpAnchor?.progress(otpNowMs)
            ?: (remainingSec.toFloat() / revealed.resolvedOtpPeriod().toFloat()).coerceIn(0f, 1f)
        val isLow = remainingSec <= 5
        val label = if (activeOtpType == "steam") {
            store.t("vaultOtpSteamLive", mapOf("seconds" to remainingSec))
        } else {
            store.t("vaultTotpLive", mapOf("seconds" to remainingSec))
        }
        val labelColor by animateColorAsState(
            targetValue = if (isLow) p.danger else p.mute,
            animationSpec = PebbleMotion.fastTween(reducedMotion),
            label = "vault_totp_label_color",
        )
        val ringColor by animateColorAsState(
            targetValue = if (isLow) p.danger else p.accent,
            animationSpec = PebbleMotion.fastTween(reducedMotion),
            label = "vault_totp_ring_color",
        )
        val animatedProgress by animateFloatAsState(
            targetValue = rawProgress,
            animationSpec = PebbleMotion.viewTween(reducedMotion),
            label = "vault_totp_progress",
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = label,
                    color = labelColor,
                    fontSize = PebbleFont.caption,
                    fontWeight = FontWeight.Medium,
                    style = TextStyle(fontFeatureSettings = "tnum"),
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    if (isRefreshingOtp) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(16.dp),
                            strokeWidth = 2.dp,
                            color = ringColor,
                            trackColor = p.s2,
                        )
                    } else {
                        CircularProgressIndicator(
                            progress = { animatedProgress },
                            modifier = Modifier.size(16.dp),
                            strokeWidth = 2.dp,
                            color = ringColor,
                            trackColor = p.s2,
                        )
                    }
                    AnimatedContent(
                        targetState = code,
                        transitionSpec = {
                            fadeIn(PebbleMotion.viewTween(reducedMotion)) togetherWith fadeOut(PebbleMotion.fastTween(reducedMotion))
                        },
                        label = "vault_totp_code",
                    ) { currentCode ->
                        SelectionContainer {
                            Text(
                                text = currentCode,
                                color = p.text,
                                fontSize = PebbleFont.body,
                                fontWeight = FontWeight.SemiBold,
                                fontFamily = MonoFont,
                                style = TextStyle(fontFeatureSettings = "tnum"),
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
            TextButton(onClick = { onCopy(); copied = true }) {
                Text(store.t("vaultCopyTotp"), fontSize = PebbleFont.caption, color = copyColor)
            }
        }
    }
}
@Composable private fun VaultSecretRow(label: String, value: String, copyTitle: String, emphasize: Boolean = false, onCopy: () -> Unit) {
    val p = LocalPalette.current
    val reducedMotion = rememberPebbleReducedMotion()
    var copied by remember(value) { mutableStateOf(false) }
    LaunchedEffect(copied) {
        if (copied) {
            delay(1400L)
            copied = false
        }
    }
    val copyColor by animateColorAsState(
        targetValue = if (copied) p.sageInk else p.text,
        animationSpec = PebbleMotion.fastTween(reducedMotion),
        label = "vault_copy_color",
    )
    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(text = label, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
            SelectionContainer { Text(text = value, color = p.text, fontSize = if (emphasize) PebbleFont.body else PebbleFont.caption, fontWeight = if (emphasize) FontWeight.SemiBold else FontWeight.Normal, fontFamily = MonoFont, maxLines = 2, overflow = TextOverflow.Ellipsis) }
        }
        TextButton(onClick = { onCopy(); copied = true }) { Text(copyTitle, fontSize = PebbleFont.caption, color = copyColor) }
    }
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
private fun VaultEditorBottomSheet(store: PebbleStore, initialCategory: VaultEditorCategory, editingItem: VaultItemSummary?, onDismiss: () -> Unit, onSavedItem: (VaultItemSummary, String) -> Unit) {
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    var createDupConflict by remember(editingItem?.id) { mutableStateOf<VaultDuplicateDetectedPayload?>(null) }
    var pendingCreateInput by remember(editingItem?.id) { mutableStateOf<VaultUpsertInput?>(null) }
    var category by remember {
        mutableStateOf(
            when (editingItem?.kind) {
                "ssh_key" -> VaultEditorCategory.SSH_KEY
                "website_login" -> VaultEditorCategory.WEBSITE_LOGIN
                "passkey" -> VaultEditorCategory.PASSKEY
                "personal_info" -> VaultEditorCategory.PERSONAL_INFO
                "system_key" -> if (editingItem.subkind == "os_password") VaultEditorCategory.OS_PASSWORD else VaultEditorCategory.API_ENV
                else -> initialCategory
            },
        )
    }
    var title by remember { mutableStateOf(editingItem?.title.orEmpty()) }; var url by remember { mutableStateOf(editingItem?.url.orEmpty()) }; var username by remember { mutableStateOf(editingItem?.username.orEmpty()) }; var password by remember { mutableStateOf("") }; var totpSecret by remember { mutableStateOf("") }; var otpType by remember { mutableStateOf(editingItem?.otpType?.takeIf { it.isNotBlank() } ?: "totp") }; var recoveryCodesText by remember { mutableStateOf("") }; var passkeyRpId by remember { mutableStateOf(editingItem?.passkeyRpId.orEmpty()) }; var passkeyRpName by remember { mutableStateOf(editingItem?.passkeyRpName.orEmpty()) }; var passkeyAlgorithm by remember { mutableStateOf(editingItem?.passkeyAlgorithm ?: -7) }; var generatePasskey by remember { mutableStateOf(editingItem == null) }; var passkeyPrivateKey by remember { mutableStateOf("") }; var envText by remember { mutableStateOf("") }; var nextCustomFieldId by remember { mutableStateOf(2) }; var customFields by remember { mutableStateOf(listOf(VaultCustomFieldDraft(1, "", ""))) }; var sshGenerate by remember { mutableStateOf(editingItem == null) }; var privateKey by remember { mutableStateOf("") }; var passphrase by remember { mutableStateOf("") }; var sshHost by remember { mutableStateOf(editingItem?.sshHost.orEmpty()) }; var sshPort by remember { mutableStateOf((editingItem?.sshPort ?: 22).toString()) }; var targetNodeId by remember { mutableStateOf(editingItem?.targetNodeId.orEmpty()) }; var note by remember { mutableStateOf("") }; var autoApprove by remember { mutableStateOf(editingItem?.autoApprove ?: true) }; var saving by remember { mutableStateOf(false) }; var formError by remember { mutableStateOf("") }; var categoryMenuOpen by remember { mutableStateOf(false) }; var nodeMenuOpen by remember { mutableStateOf(false) }
    val nodeOptions = remember(store.serverInfo?.hostId, store.nodes) { val list = ArrayList<Pair<String, String>>(); val seen = HashSet<String>(); store.serverInfo?.hostId?.takeIf { it.isNotBlank() }?.let { selfId -> seen.add(selfId); list.add(selfId to selfId) }; store.nodes.forEach { n -> if (seen.add(n.id)) { list.add(n.id to (n.name?.takeIf { it.isNotBlank() } ?: n.id)) } }; list }
    LaunchedEffect(editingItem?.id) { val item = editingItem ?: return@LaunchedEffect; runCatching { store.revealVaultItem(item.id) }.getOrNull()?.let { rev -> password = rev.secret.password.orEmpty(); totpSecret = rev.secret.totpSecret.orEmpty(); otpType = rev.secret.otpType?.takeIf { it.isNotBlank() } ?: rev.item.otpType?.takeIf { it.isNotBlank() } ?: "totp"; recoveryCodesText = rev.secret.recoveryCodes?.joinToString("\n").orEmpty(); passkeyPrivateKey = rev.secret.passkeyPrivateKey.orEmpty(); envText = formatVaultEnvText(rev.secret.env); val cfMap = rev.secret.customFields; if (!cfMap.isNullOrEmpty()) { var seq = 1; customFields = cfMap.keys.sorted().map { k -> VaultCustomFieldDraft(seq++, k, cfMap[k].orEmpty()) }; nextCustomFieldId = seq }; privateKey = rev.secret.privateKey.orEmpty(); passphrase = rev.secret.passphrase.orEmpty(); note = rev.secret.note.orEmpty() } }
    ModalBottomSheet(onDismissRequest = { if (!saving) onDismiss() }, sheetState = sheetState, containerColor = p.card) {
        Column(modifier = Modifier .fillMaxWidth() .verticalScroll(rememberScrollState()) .navigationBarsPadding() .imePadding() .padding(horizontal = 20.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            Text(text = store.t(if (editingItem != null) "vaultEdit" else "vaultAdd"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold); if (formError.isNotEmpty()) { StatusTextBanner(text = formError, error = true) }
            if (editingItem == null) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(store.t("vaultKindLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                    OutlinedButton(onClick = { categoryMenuOpen = true }, modifier = Modifier.fillMaxWidth()) { Unit; Text(store.t(category.labelKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute) }
                    DropdownMenu(expanded = categoryMenuOpen, onDismissRequest = { categoryMenuOpen = false }) {
                        VaultEditorCategory.entries.forEach { cat -> DropdownMenuItem(text = { Text(store.t(cat.labelKey), fontSize = PebbleFont.body) }, onClick = { category = cat; categoryMenuOpen = false })
                        }
                    }
                }
            }
            OutlinedTextField(value = title, onValueChange = { title = it }, singleLine = true, label = { Text(store.t("vaultFieldTitle"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("vaultFieldTitlePh"), fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            if (category == VaultEditorCategory.WEBSITE_LOGIN) {
                OutlinedTextField(value = url, onValueChange = { url = it }, singleLine = true, label = { Text(store.t("vaultFieldUrl"), fontSize = PebbleFont.caption) }, placeholder = { Text("https://github.com", fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = username, onValueChange = { username = it }, singleLine = true, label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = password, onValueChange = { password = it }, singleLine = true, visualTransformation = PasswordVisualTransformation(), label = { Text(store.t("vaultFieldPassword"), fontSize = PebbleFont.caption) }, placeholder = if (editingItem != null) { { Text(store.t("vaultFieldPasswordKeepPh"), fontSize = PebbleFont.secondary, color = p.mute) } } else { null }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                OutlinedTextField(value = totpSecret, onValueChange = { totpSecret = it }, singleLine = true, label = { Text(store.t("vaultFieldTotp"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("vaultFieldTotpPh"), fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                Text(store.t("vaultFieldOtpType"), color = p.mute, fontSize = PebbleFont.caption)
                val otpModes = listOf("totp" to "TOTP", "hotp" to "HOTP", "steam" to "Steam")
                ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = otpModes, selected = otpType, fontSize = PebbleFont.caption, onSelect = { otpType = it })
                OutlinedTextField(value = recoveryCodesText, onValueChange = { recoveryCodesText = it }, minLines = 3, maxLines = 6, label = { Text(store.t("vaultFieldRecoveryCodes"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("vaultFieldRecoveryCodesPh"), fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            }
            if (category == VaultEditorCategory.PASSKEY) {
                OutlinedTextField(value = passkeyRpId, onValueChange = { passkeyRpId = it }, singleLine = true, label = { Text(store.t("vaultFieldPasskeyRpId"), fontSize = PebbleFont.caption) }, placeholder = { Text("github.com", fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                OutlinedTextField(value = passkeyRpName, onValueChange = { passkeyRpName = it }, singleLine = true, label = { Text(store.t("vaultFieldPasskeyRpName"), fontSize = PebbleFont.caption) }, placeholder = { Text("GitHub", fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                OutlinedTextField(value = username, onValueChange = { username = it }, singleLine = true, label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                Text(store.t("vaultFieldPasskeyAlg"), color = p.mute, fontSize = PebbleFont.caption)
                val algOptions = listOf(-7 to "ES256", -8 to "EdDSA")
                ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = algOptions, selected = passkeyAlgorithm, fontSize = PebbleFont.caption, onSelect = { passkeyAlgorithm = it })
                if (editingItem == null) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                        Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text(store.t("vaultFieldPasskeyGenerate"), color = p.text, fontSize = PebbleFont.body)
                            Text(store.t("vaultFieldPasskeyGenerateDesc"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                        PebbleSwitch(checked = generatePasskey, onCheckedChange = { generatePasskey = it })
                    }
                }
                if (editingItem != null || !generatePasskey) {
                    OutlinedTextField(value = passkeyPrivateKey, onValueChange = { passkeyPrivateKey = it }, minLines = 4, maxLines = 8, label = { Text(store.t("vaultFieldPasskeyPrivateKey"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("vaultFieldPasskeyPrivateKeyPh"), fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                }
            }
            if (category == VaultEditorCategory.PERSONAL_INFO) {
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(store.t("vaultCustomFieldsLabel"), color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium)
                    TextButton(onClick = { val id = nextCustomFieldId++; customFields = customFields + VaultCustomFieldDraft(id, "", "") }) {
                        Text(store.t("vaultCustomFieldAdd"), fontSize = PebbleFont.caption, color = p.accent)
                    }
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    VAULT_CUSTOM_FIELD_PRESET_KEYS.forEach { presetKey ->
                        val label = store.t(presetKey)
                        FilterChip(
                            selected = customFields.any { it.key.trim().equals(label, ignoreCase = true) },
                            onClick = {
                                if (customFields.none { it.key.trim().equals(label, ignoreCase = true) }) {
                                    val emptyIdx = customFields.indexOfFirst { it.key.isBlank() && it.value.isBlank() }
                                    customFields = if (emptyIdx >= 0) {
                                        customFields.mapIndexed { idx, row -> if (idx == emptyIdx) row.copy(key = label) else row }
                                    } else {
                                        val id = nextCustomFieldId++
                                        customFields + VaultCustomFieldDraft(id, label, "")
                                    }
                                }
                            },
                            label = { Text("+ $label", fontSize = PebbleFont.caption) },
                            colors = FilterChipDefaults.filterChipColors(selectedContainerColor = p.sel, selectedLabelColor = p.text, labelColor = p.text2),
                        )
                    }
                }
                if (customFields.isEmpty()) {
                    Text(store.t("vaultCustomFieldEmptyHint"), color = p.mute, fontSize = PebbleFont.caption)
                } else {
                    customFields.forEach { row ->
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                OutlinedTextField(
                                    value = row.key,
                                    onValueChange = { v -> customFields = customFields.map { if (it.id == row.id) it.copy(key = v) else it } },
                                    singleLine = true,
                                    placeholder = { Text(store.t("vaultCustomFieldNamePh"), fontSize = PebbleFont.caption, color = p.mute) },
                                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.weight(0.9f),
                                )
                                OutlinedTextField(
                                    value = row.value,
                                    onValueChange = { v -> customFields = customFields.map { if (it.id == row.id) it.copy(value = v) else it } },
                                    singleLine = true,
                                    placeholder = { Text(store.t("vaultCustomFieldValuePh"), fontSize = PebbleFont.caption, color = p.mute) },
                                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary),
                                    colors = pebbleFieldColors(),
                                    modifier = Modifier.weight(1.2f),
                                )
                                TextButton(onClick = { customFields = customFields.filterNot { it.id == row.id } }, contentPadding = PaddingValues(horizontal = 6.dp, vertical = 4.dp)) {
                                    Text(store.t("vaultCustomFieldRemove"), fontSize = PebbleFont.caption, color = p.danger)
                                }
                            }
                        }
                    }
                }
                Text(store.t("vaultCustomFieldsHint"), color = p.mute, fontSize = PebbleFont.caption)
            }
            if (category == VaultEditorCategory.OS_PASSWORD || category == VaultEditorCategory.API_ENV) {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(store.t("vaultFieldTargetNode"), color = p.mute, fontSize = PebbleFont.caption)
                    OutlinedButton(onClick = { nodeMenuOpen = true }, modifier = Modifier.fillMaxWidth()) { Unit; val currentLabel = if (targetNodeId.isBlank()) { store.t("vaultAllNodes") } else { nodeOptions.firstOrNull { it.first == targetNodeId }?.second ?: targetNodeId }; Text(currentLabel, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute) }
                    DropdownMenu(expanded = nodeMenuOpen, onDismissRequest = { nodeMenuOpen = false }) {
                        DropdownMenuItem(text = { Text(store.t("vaultAllNodes"), fontSize = PebbleFont.body) }, onClick = { targetNodeId = ""; nodeMenuOpen = false })
                        nodeOptions.forEach { (nid, label) -> DropdownMenuItem(text = { Text(label, fontSize = PebbleFont.body) }, onClick = { targetNodeId = nid; nodeMenuOpen = false })
                        }
                    }
                }
            }
            if (category == VaultEditorCategory.OS_PASSWORD) { OutlinedTextField(value = username, onValueChange = { username = it }, singleLine = true, label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = password, onValueChange = { password = it }, singleLine = true, visualTransformation = PasswordVisualTransformation(), label = { Text(store.t("vaultFieldPassword"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) }; if (category == VaultEditorCategory.API_ENV) { OutlinedTextField(value = envText, onValueChange = { envText = it }, minLines = 4, maxLines = 8, label = { Text(store.t("vaultFieldEnvText"), fontSize = PebbleFont.caption) }, placeholder = { Text(store.t("vaultFieldEnvPh"), fontSize = PebbleFont.secondary, color = p.mute) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) }
            if (category == VaultEditorCategory.SSH_KEY) {
                if (editingItem == null) { val sshModes = listOf(true to store.t("vaultFieldSshModeGen"), false to store.t("vaultFieldSshModeImport")); ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = sshModes, selected = sshGenerate, fontSize = PebbleFont.caption, onSelect = { sshGenerate = it }) }; if (editingItem != null || !sshGenerate) { OutlinedTextField(value = privateKey, onValueChange = { privateKey = it }, minLines = 4, maxLines = 8, label = { Text(store.t("vaultFieldPrivateKey"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()); OutlinedTextField(value = passphrase, onValueChange = { passphrase = it }, singleLine = true, visualTransformation = PasswordVisualTransformation(), label = { Text(store.t("vaultFieldPassphrase"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) { OutlinedTextField(value = username, onValueChange = { username = it }, singleLine = true, label = { Text(store.t("vaultFieldUsername"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.weight(1f)); OutlinedTextField(value = sshPort, onValueChange = { sshPort = it }, singleLine = true, keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), label = { Text(store.t("vaultFieldSshPort"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.weight(0.5f)) }
                OutlinedTextField(value = sshHost, onValueChange = { sshHost = it }, singleLine = true, label = { Text(store.t("vaultFieldSshHost"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            }
            OutlinedTextField(value = note, onValueChange = { note = it }, singleLine = true, label = { Text(store.t("vaultFieldNote"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) { Unit; Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { Unit; Text(store.t("vaultAutoApprove"), color = p.text, fontSize = PebbleFont.body); Text(store.t("vaultAutoApproveDesc"), color = p.mute, fontSize = PebbleFont.caption) }; PebbleSwitch(checked = autoApprove, onCheckedChange = { autoApprove = it }) }
            if (editingItem == null) {
                createDupConflict?.let { dup ->
                    VaultPreWriteDuplicateCard(
                        store = store,
                        conflict = dup,
                        busy = saving,
                        onAction = { mode, targetId ->
                            val pending = pendingCreateInput ?: return@VaultPreWriteDuplicateCard
                            if (saving) return@VaultPreWriteDuplicateCard
                            saving = true
                            formError = ""
                            scope.launch {
                                runCatching {
                                    store.createVaultItemWithDedup(
                                        pending.copy(
                                            checkDuplicate = null,
                                            dedupMode = mode,
                                            dedupTargetId = targetId,
                                        ),
                                    )
                                }.onSuccess { res ->
                                    createDupConflict = null
                                    pendingCreateInput = null
                                    val msg = when (mode) {
                                        "overwrite" -> store.t("vaultPreWriteUpdatedToast", mapOf("title" to res.item.title))
                                        "merge_enrich" -> store.t("vaultPreWriteEnrichedToast", mapOf("title" to res.item.title))
                                        else -> store.t("vaultSavedToast")
                                    }
                                    onSavedItem(res.item, msg)
                                }.onFailure { err ->
                                    formError = err.message ?: ""
                                }
                                saving = false
                            }
                        },
                    )
                }
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) { Unit;
                TextButton(onClick = { createDupConflict = null; pendingCreateInput = null; onDismiss() }, enabled = !saving) { Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary) }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = {
                        if (saving) return@Button
                        saving = true; formError = ""
                        val kind = when (category) {
                            VaultEditorCategory.WEBSITE_LOGIN -> "website_login"
                            VaultEditorCategory.PERSONAL_INFO -> "personal_info"
                            VaultEditorCategory.PASSKEY -> "passkey"
                            VaultEditorCategory.SSH_KEY -> "ssh_key"
                            else -> "system_key"
                        }
                        val subkind = when (category) {
                            VaultEditorCategory.API_ENV, VaultEditorCategory.OS_PASSWORD -> category.raw
                            else -> null
                        }
                        val parsedRecovery = if (category == VaultEditorCategory.WEBSITE_LOGIN) {
                            parseVaultRecoveryCodes(recoveryCodesText).takeIf { it.isNotEmpty() || editingItem != null }
                        } else {
                            null
                        }
                        val parsedCustomFields = if (category == VaultEditorCategory.PERSONAL_INFO) {
                            buildMap<String, String> {
                                customFields.forEach { row ->
                                    val k = row.key.trim()
                                    if (k.isNotEmpty()) put(k, row.value.trim())
                                }
                            }
                        } else {
                            null
                        }
                        val input = VaultUpsertInput(
                            kind = kind,
                            subkind = subkind,
                            title = title.trim(),
                            url = if (category == VaultEditorCategory.WEBSITE_LOGIN) url.trim() else null,
                            username = if (category != VaultEditorCategory.API_ENV && category != VaultEditorCategory.PERSONAL_INFO) username.trim() else null,
                            password = if ((category == VaultEditorCategory.WEBSITE_LOGIN || category == VaultEditorCategory.OS_PASSWORD) && (editingItem == null || password.isNotEmpty())) password else null,
                            totpSecret = if (category == VaultEditorCategory.WEBSITE_LOGIN) totpSecret.trim() else null,
                            otpType = if (category == VaultEditorCategory.WEBSITE_LOGIN) otpType else null,
                            recoveryCodes = parsedRecovery,
                            generatePasskey = if (category == VaultEditorCategory.PASSKEY && editingItem == null && generatePasskey) true else null,
                            passkeyRpId = if (category == VaultEditorCategory.PASSKEY) passkeyRpId.trim() else null,
                            passkeyRpName = if (category == VaultEditorCategory.PASSKEY) passkeyRpName.trim().takeIf { it.isNotEmpty() } else null,
                            passkeyAlgorithm = if (category == VaultEditorCategory.PASSKEY) passkeyAlgorithm else null,
                            passkeyPrivateKey = if (category == VaultEditorCategory.PASSKEY && (editingItem != null || !generatePasskey) && passkeyPrivateKey.isNotBlank()) passkeyPrivateKey else null,
                            env = if (category == VaultEditorCategory.API_ENV) parseVaultEnvText(envText) else null,
                            customFields = parsedCustomFields,
                            generateSsh = if (category == VaultEditorCategory.SSH_KEY && editingItem == null && sshGenerate) true else null,
                            privateKey = if (category == VaultEditorCategory.SSH_KEY && (editingItem != null || !sshGenerate) && privateKey.isNotBlank()) privateKey else null,
                            passphrase = if (category == VaultEditorCategory.SSH_KEY && (editingItem != null || !sshGenerate)) passphrase else null,
                            sshHost = if (category == VaultEditorCategory.SSH_KEY) sshHost.trim() else null,
                            sshPort = if (category == VaultEditorCategory.SSH_KEY) (sshPort.toIntOrNull() ?: 22) else null,
                            targetNodeId = targetNodeId.trim(),
                            note = note,
                            autoApprove = autoApprove,
                        )
                        scope.launch {
                            if (editingItem != null) {
                                runCatching { store.updateVaultItem(editingItem.id, input) }
                                    .onSuccess { saved -> onSavedItem(saved, store.t("vaultSavedToast")) }
                                    .onFailure { err -> formError = err.message ?: "" }
                            } else {
                                createDupConflict = null
                                pendingCreateInput = input
                                runCatching { store.createVaultItemWithDedup(input.copy(checkDuplicate = true)) }
                                    .onSuccess { res ->
                                        createDupConflict = null
                                        pendingCreateInput = null
                                        val msg = if (res.reused) {
                                            store.t("vaultPreWriteReusedToast", mapOf("title" to res.item.title))
                                        } else {
                                            store.t("vaultSavedToast")
                                        }
                                        onSavedItem(res.item, msg)
                                    }
                                    .onFailure { err ->
                                        val dup = parseVaultDuplicateError(err)
                                        if (dup != null) {
                                            createDupConflict = dup
                                            formError = ""
                                        } else {
                                            formError = err.message ?: ""
                                        }
                                    }
                            }
                            saving = false
                        }
                    },
                    enabled = !saving,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) { Text(text = store.t(if (saving) "saving" else "save"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold) }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
}
internal enum class VaultImportSourceTab(val raw: String, val labelKey: String) {
    APPLE("apple", "vaultImportTabApple"),
    BROWSER("browser", "vaultImportTabBrowser"),
    FILE("file", "vaultImportTabFile"),
    DEVELOPER("developer", "vaultImportTabDev"),
}

internal data class VaultImportPreviewCounts(
    val newCount: Int,
    val enrichedCount: Int,
    val identicalCount: Int,
    val conflictCount: Int,
)

internal fun summarizeVaultImportPreviewCounts(res: VaultImportResult): VaultImportPreviewCounts {
    if (res.preview.isEmpty()) {
        return VaultImportPreviewCounts(
            newCount = res.added,
            enrichedCount = res.enriched,
            identicalCount = res.identical,
            conflictCount = res.conflicts,
        )
    }
    var n = 0
    var e = 0
    var id = 0
    var c = 0
    for (item in res.preview) {
        when ((item.matchStatus ?: if (item.conflict) "conflict" else "new").lowercase()) {
            "identical" -> id += 1
            "enrichable", "enriched" -> e += 1
            "conflict" -> c += 1
            else -> n += 1
        }
    }
    return VaultImportPreviewCounts(newCount = n, enrichedCount = e, identicalCount = id, conflictCount = c)
}

internal fun mapVaultBrowserErrorCodeToKey(code: String?): String? = when (code?.trim()?.lowercase()) {
    "browser_keychain_denied" -> "vaultBrowserErrKeychainDenied"
    "browser_keychain_locked" -> "vaultBrowserErrKeychainLocked"
    "browser_keychain_not_found" -> "vaultBrowserErrKeychainNotFound"
    "browser_app_bound_encryption" -> "vaultBrowserErrAppBound"
    "browser_not_found" -> "vaultBrowserErrNotFound"
    "browser_profile_not_found" -> "vaultBrowserErrProfileNotFound"
    "browser_unsupported_os" -> "vaultBrowserErrUnsupportedOS"
    "browser_decrypt_failed" -> "vaultBrowserErrDecryptFailed"
    else -> null
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
private fun VaultImportBottomSheet(store: PebbleStore, onDismiss: () -> Unit, onImported: (VaultImportResult) -> Unit) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    val authenticator = remember(context) { OwnerAuthPromptHelper.defaultAuthenticator(context) }

    var tab by remember { mutableStateOf(VaultImportSourceTab.APPLE) }
    var fileSource by remember { mutableStateOf("auto") }
    var fileSourceMenuOpen by remember { mutableStateOf(false) }
    var devFormat by remember { mutableStateOf("pebble_vault") }
    var devFormatMenuOpen by remember { mutableStateOf(false) }
    var content by remember { mutableStateOf("") }
    var filename by remember { mutableStateOf("") }
    var showPaste by remember { mutableStateOf(false) }
    var passphrase by remember { mutableStateOf("") }
    var dotEnvMode by remember { mutableStateOf("split") }
    var groupTitle by remember { mutableStateOf("") }
    var onConflict by remember { mutableStateOf("merge") }
    var requireConfirm by remember { mutableStateOf(true) }

    var browserStatus by remember { mutableStateOf<VaultLocalBrowsersStatus?>(null) }
    var browserLoading by remember { mutableStateOf(false) }
    var selectedBrowser by remember { mutableStateOf("chrome") }
    var selectedProfileId by remember { mutableStateOf("") }
    var browserMenuOpen by remember { mutableStateOf(false) }
    var profileMenuOpen by remember { mutableStateOf(false) }
    var browserFallbackCsv by remember { mutableStateOf(false) }
    var browserScanSummary by remember { mutableStateOf<Triple<Int, Int, Int>?>(null) }

    var preview by remember { mutableStateOf<VaultImportResult?>(null) }
    var previewMode by remember { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    var busyLabel by remember { mutableStateOf("") }
    var formError by remember { mutableStateOf("") }

    var pendingPinBrowserReq by remember { mutableStateOf<VaultBrowserImportRequest?>(null) }
    var pinError by remember { mutableStateOf("") }
    var pinBusy by remember { mutableStateOf(false) }

    val installedBrowsers = remember(browserStatus) {
        browserStatus?.browsers?.filter { it.installed && it.profiles.isNotEmpty() }.orEmpty()
    }
    val activeBrowser: VaultBrowserAvailability? = remember(installedBrowsers, selectedBrowser) {
        installedBrowsers.firstOrNull { it.browser == selectedBrowser } ?: installedBrowsers.firstOrNull()
    }
    LaunchedEffect(activeBrowser) {
        val b = activeBrowser ?: return@LaunchedEffect
        if (b.profiles.none { it.profileId == selectedProfileId }) {
            selectedProfileId = b.profiles.firstOrNull()?.profileId.orEmpty()
        }
    }

    fun resetPreview() {
        preview = null
        previewMode = null
        browserScanSummary = null
        formError = ""
    }

    fun loadBrowsers() {
        if (browserLoading) return
        browserLoading = true
        scope.launch {
            runCatching { store.fetchVaultImportBrowsers() }
                .onSuccess { status ->
                    browserStatus = status
                    val avail = status.browsers.filter { it.installed && it.profiles.isNotEmpty() }
                    val first = avail.firstOrNull { it.browser == selectedBrowser } ?: avail.firstOrNull()
                    if (first != null) {
                        selectedBrowser = first.browser
                        selectedProfileId = first.profiles.firstOrNull()?.profileId.orEmpty()
                    }
                }
                .onFailure {
                    browserStatus = VaultLocalBrowsersStatus(supported = false, os = "", browsers = emptyList())
                }
            browserLoading = false
        }
    }

    LaunchedEffect(tab) {
        if (tab == VaultImportSourceTab.BROWSER && browserStatus == null && !browserLoading) {
            loadBrowsers()
        }
    }

    val openDocLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            val text = withContext(Dispatchers.IO) {
                runCatching {
                    context.contentResolver.openInputStream(uri)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }
                }.getOrNull()
            }
            if (text != null) {
                content = text
                filename = uri.lastPathSegment?.substringAfterLast('/') ?: "import"
                resetPreview()
            }
        }
    }

    fun runFileImport(dryRun: Boolean) {
        if (busy || content.isBlank()) return
        busy = true
        busyLabel = if (dryRun) store.t("vaultPreviewBtn") else store.t("vaultImportBrowserApplying")
        formError = ""
        val resolvedFormat: String? = when (tab) {
            VaultImportSourceTab.DEVELOPER -> devFormat
            VaultImportSourceTab.BROWSER -> "csv"
            else -> null
        }
        val resolvedSource: String? = when (tab) {
            VaultImportSourceTab.APPLE -> "icloud"
            VaultImportSourceTab.BROWSER -> if (selectedBrowser == "edge") "edge" else "chrome"
            VaultImportSourceTab.FILE -> if (fileSource == "auto") null else fileSource
            VaultImportSourceTab.DEVELOPER -> null
        }
        val req = VaultImportRequest(
            format = resolvedFormat,
            source = resolvedSource,
            content = content,
            filename = filename.ifBlank { null },
            passphrase = if (tab == VaultImportSourceTab.DEVELOPER && passphrase.isNotEmpty()) passphrase else null,
            keyPassphrase = if (tab == VaultImportSourceTab.DEVELOPER && passphrase.isNotEmpty()) passphrase else null,
            title = if (tab == VaultImportSourceTab.DEVELOPER && groupTitle.isNotBlank()) groupTitle else null,
            dotEnvMode = if (tab == VaultImportSourceTab.DEVELOPER && devFormat == "dotenv") dotEnvMode else null,
            onConflict = onConflict,
            autoApprove = !requireConfirm,
            dryRun = dryRun,
        )
        scope.launch {
            runCatching { store.importVaultItems(req) }
                .onSuccess { res ->
                    if (dryRun) {
                        preview = res
                        previewMode = "file"
                    } else {
                        onImported(res)
                    }
                }
                .onFailure { err -> formError = err.message ?: "" }
            busy = false
            busyLabel = ""
        }
    }

    fun formatBrowserThrowable(err: Throwable): String {
        val code = (err as? HubException)?.code
        val key = mapVaultBrowserErrorCodeToKey(code)
        if (key != null) return store.t(key)
        return OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
    }

    fun runBrowserImport(dryRun: Boolean) {
        val br = activeBrowser ?: return
        if (busy || pinBusy) return
        busy = true
        busyLabel = if (dryRun) store.t("vaultImportBrowserScanning") else store.t("vaultImportBrowserApplying")
        formError = ""
        val req = VaultBrowserImportRequest(
            browser = br.browser,
            profileId = selectedProfileId.ifBlank { br.profiles.firstOrNull()?.profileId },
            onConflict = onConflict,
            autoApprove = !requireConfirm,
            dryRun = dryRun,
        )
        val promptTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_prompt_title)
        val promptSubtitle = store.t("ownerAuthReasonVaultBrowserImport")
        val cancelLabel = store.t("cancel")
        scope.launch {
            try {
                when (
                    val res = executeWithPlanAOwnerAuth(
                        action = OwnerAuthProtocol.ACTION_VAULT_BROWSER_IMPORT,
                        title = promptTitle,
                        subtitle = promptSubtitle,
                        cancelLabel = cancelLabel,
                        authenticator = authenticator,
                        localErrorMessage = { OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, it) },
                        throwableErrorMessage = { formatBrowserThrowable(it) },
                    ) { headers ->
                        store.importVaultFromBrowser(req, ownerAuthHeaders = headers)
                    }
                ) {
                    is OwnerAuthExecutionResult.Success -> {
                        val bRes = res.value
                        browserScanSummary = Triple(
                            bRes.scannedRows,
                            bRes.decryptedRows,
                            bRes.skippedEmpty + bRes.decryptFailed + bRes.appBoundSkipped,
                        )
                        if (dryRun) {
                            preview = bRes.toImportResult()
                            previewMode = "browser"
                        } else {
                            onImported(bRes.toImportResult())
                        }
                    }
                    is OwnerAuthExecutionResult.NeedsPinFallback -> {
                        pendingPinBrowserReq = req
                        pinError = res.message
                    }
                    is OwnerAuthExecutionResult.Failed -> {
                        formError = res.message
                    }
                }
            } catch (ce: CancellationException) {
                throw ce
            } finally {
                busy = false
                busyLabel = ""
            }
        }
    }

    val fileSourceOptions = listOf(
        "auto" to "vaultImportSourceAuto",
        "1password" to "vaultImportSource1Password",
        "bitwarden" to "vaultImportSourceBitwarden",
        "chrome" to "vaultImportSourceChrome",
        "edge" to "vaultImportSourceEdge",
        "icloud" to "vaultImportSourceIcloud",
    )
    val devFormatOptions = listOf(
        "pebble_vault" to "vaultImportFormatVault",
        "dotenv" to "vaultImportFormatDotEnv",
        "ssh_key" to "vaultImportFormatSsh",
    )

    val useBrowserDirect = tab == VaultImportSourceTab.BROWSER && !browserFallbackCsv
    val canRunPrimary = when {
        busy || pinBusy -> false
        preview != null -> (preview?.total ?: 0) > 0
        useBrowserDirect -> browserStatus?.supported == true && activeBrowser != null
        else -> content.isNotBlank()
    }

    ModalBottomSheet(onDismissRequest = { if (!busy && !pinBusy) onDismiss() }, sheetState = sheetState, containerColor = p.card) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 20.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(text = store.t("vaultImportTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
            if (formError.isNotEmpty()) {
                StatusTextBanner(text = formError, error = true)
            }
            if (busy && busyLabel.isNotBlank()) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                    Text(text = busyLabel, color = p.mute, fontSize = PebbleFont.caption)
                }
            }

            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                VaultImportSourceTab.entries.forEach { tEntry ->
                    FilterChip(
                        selected = tab == tEntry,
                        enabled = !busy && !pinBusy,
                        onClick = {
                            tab = tEntry
                            browserFallbackCsv = false
                            resetPreview()
                        },
                        label = { Text(text = store.t(tEntry.labelKey), fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        colors = FilterChipDefaults.filterChipColors(selectedContainerColor = p.sel, selectedLabelColor = p.text, labelColor = p.text2),
                    )
                }
            }

            val currentPreview = preview
            if (currentPreview != null) {
                val counts = remember(currentPreview) { summarizeVaultImportPreviewCounts(currentPreview) }
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        TagPill(text = store.t("vaultImportPreviewNewCount", mapOf("n" to counts.newCount)), bg = p.card, fg = p.accent)
                        TagPill(text = store.t("vaultImportPreviewEnrichedCount", mapOf("n" to counts.enrichedCount)), bg = p.card, fg = p.sageInk)
                        TagPill(text = store.t("vaultImportPreviewIdenticalCount", mapOf("n" to counts.identicalCount)), bg = p.card, fg = p.mute)
                        TagPill(text = store.t("vaultImportPreviewConflictCount", mapOf("n" to counts.conflictCount)), bg = p.card, fg = p.busyInk)
                    }
                    browserScanSummary?.let { (scanned, decrypted, skipped) ->
                        Text(
                            text = store.t(
                                "vaultImportBrowserScanSummary",
                                mapOf("scanned" to scanned, "decrypted" to decrypted, "skipped" to skipped),
                            ),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    if (currentPreview.preview.isEmpty()) {
                        Text(
                            text = store.t(if (previewMode == "browser") "vaultImportBrowserEmptyResult" else "vaultImportPreviewEmpty"),
                            color = p.mute,
                            fontSize = PebbleFont.secondary,
                        )
                    } else {
                        currentPreview.preview.take(25).forEach { item ->
                            val statusKey = when (item.matchStatus) {
                                "identical" -> "vaultImportMatchIdentical"
                                "enrichable", "enriched" -> "vaultImportMatchEnriched"
                                "conflict" -> "vaultImportMatchConflict"
                                else -> "vaultImportMatchNew"
                            }
                            val statusColor = when (item.matchStatus) {
                                "identical" -> p.mute
                                "enrichable", "enriched" -> p.sageInk
                                "conflict" -> p.busyInk
                                else -> p.text
                            }
                            val detail = buildString {
                                if (item.mergedFields.isNotEmpty()) append(item.mergedFields.joinToString(", "))
                                item.conflictReason?.takeIf { it.isNotBlank() }?.let { reason ->
                                    if (isNotEmpty()) append(" · ")
                                    append(reason)
                                }
                            }
                            Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    Text(text = item.title.ifBlank { item.kind }, color = p.text, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.weight(1f))
                                    Text(text = store.t(statusKey), color = statusColor, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                }
                                if (detail.isNotEmpty()) {
                                    Text(text = detail, color = p.mute, fontSize = PebbleFont.caption, maxLines = 2, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                        if (currentPreview.preview.size > 25) {
                            Text(text = store.t("vaultImportMoreItems", mapOf("count" to (currentPreview.preview.size - 25))), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                }
            } else {
                when (tab) {
                    VaultImportSourceTab.APPLE -> {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(12.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(text = store.t("vaultImportAppleDirectTitle"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold)
                            Text(text = store.t("vaultImportAppleDirectNonAppleHint"), color = p.mute, fontSize = PebbleFont.caption)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                FilledTonalButton(onClick = { openDocLauncher.launch(arrayOf("*/*")) }, enabled = !busy) {
                                    Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                                }
                                OutlinedButton(onClick = { showPaste = !showPaste }, enabled = !busy) {
                                    Text(text = store.t("vaultImportPasteToggle"), fontSize = PebbleFont.caption, color = p.text)
                                }
                            }
                        }
                    }

                    VaultImportSourceTab.BROWSER -> {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PebbleDimens.rowShape)
                                .background(p.s1)
                                .padding(12.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Text(text = store.t("vaultImportBrowserTitle"), color = p.text, fontSize = PebbleFont.body, fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
                                TextButton(onClick = { loadBrowsers() }, enabled = !busy && !browserLoading) {
                                    Text(text = store.t("vaultImportBrowserRefreshBtn"), color = p.accent, fontSize = PebbleFont.caption)
                                }
                            }
                            Text(text = store.t("vaultImportBrowserDesc"), color = p.mute, fontSize = PebbleFont.caption)
                            when {
                                browserLoading -> {
                                    Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.caption)
                                }
                                browserStatus?.supported != true -> {
                                    Text(text = store.t("vaultImportBrowserUnsupportedHost"), color = p.mute, fontSize = PebbleFont.caption)
                                    FilledTonalButton(onClick = { browserFallbackCsv = true; openDocLauncher.launch(arrayOf("*/*")) }) {
                                        Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                                    }
                                }
                                installedBrowsers.isEmpty() -> {
                                    Text(text = store.t("vaultImportBrowserNotInstalled"), color = p.mute, fontSize = PebbleFont.caption)
                                    FilledTonalButton(onClick = { browserFallbackCsv = true; openDocLauncher.launch(arrayOf("*/*")) }) {
                                        Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                                    }
                                }
                                !browserFallbackCsv -> {
                                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                        Text(store.t("vaultImportBrowserSelectLabel"), color = p.mute, fontSize = PebbleFont.caption)
                                        OutlinedButton(onClick = { browserMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                                            Text(activeBrowser?.displayName ?: "", color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                            Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                        }
                                        DropdownMenu(expanded = browserMenuOpen, onDismissRequest = { browserMenuOpen = false }) {
                                            installedBrowsers.forEach { b ->
                                                DropdownMenuItem(
                                                    text = { Text(b.displayName, fontSize = PebbleFont.body) },
                                                    onClick = {
                                                        selectedBrowser = b.browser
                                                        selectedProfileId = b.profiles.firstOrNull()?.profileId.orEmpty()
                                                        browserMenuOpen = false
                                                        resetPreview()
                                                    },
                                                )
                                            }
                                        }
                                    }
                                    val profiles = activeBrowser?.profiles.orEmpty()
                                    if (profiles.isNotEmpty()) {
                                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                            Text(store.t("vaultImportBrowserProfileLabel"), color = p.mute, fontSize = PebbleFont.caption)
                                            OutlinedButton(onClick = { profileMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                                                val curLabel = profiles.firstOrNull { it.profileId == selectedProfileId }?.displayName ?: profiles.first().displayName
                                                Text(curLabel, color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                                Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                            }
                                            DropdownMenu(expanded = profileMenuOpen, onDismissRequest = { profileMenuOpen = false }) {
                                                profiles.forEach { prof ->
                                                    DropdownMenuItem(
                                                        text = { Text(prof.displayName, fontSize = PebbleFont.body) },
                                                        onClick = {
                                                            selectedProfileId = prof.profileId
                                                            profileMenuOpen = false
                                                            resetPreview()
                                                        },
                                                    )
                                                }
                                            }
                                        }
                                    }
                                    Text(text = store.t("vaultImportBrowserKeychainNote"), color = p.mute, fontSize = PebbleFont.caption)
                                    TextButton(onClick = { browserFallbackCsv = true; resetPreview() }) {
                                        Text(text = store.t("vaultImportBrowserFallbackCsv"), color = p.text2, fontSize = PebbleFont.caption)
                                    }
                                }
                                else -> {
                                    TextButton(onClick = { browserFallbackCsv = false; resetPreview() }) {
                                        Text(text = store.t("vaultImportBrowserTitle"), color = p.accent, fontSize = PebbleFont.caption)
                                    }
                                    FilledTonalButton(onClick = { openDocLauncher.launch(arrayOf("*/*")) }) {
                                        Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                                    }
                                }
                            }
                        }
                    }

                    VaultImportSourceTab.FILE -> {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text(store.t("vaultImportSourceLabel"), color = p.mute, fontSize = PebbleFont.caption)
                                OutlinedButton(onClick = { fileSourceMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                                    val curKey = fileSourceOptions.firstOrNull { it.first == fileSource }?.second ?: "vaultImportSourceAuto"
                                    Text(store.t(curKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                }
                                DropdownMenu(expanded = fileSourceMenuOpen, onDismissRequest = { fileSourceMenuOpen = false }) {
                                    fileSourceOptions.forEach { (src, key) ->
                                        DropdownMenuItem(text = { Text(store.t(key), fontSize = PebbleFont.body) }, onClick = { fileSource = src; fileSourceMenuOpen = false; resetPreview() })
                                    }
                                }
                            }
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                FilledTonalButton(onClick = { openDocLauncher.launch(arrayOf("*/*")) }, enabled = !busy) {
                                    Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                                }
                                OutlinedButton(onClick = { showPaste = !showPaste }, enabled = !busy) {
                                    Text(text = store.t("vaultImportPasteToggle"), fontSize = PebbleFont.caption, color = p.text)
                                }
                            }
                        }
                    }

                    VaultImportSourceTab.DEVELOPER -> {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                Text(store.t("vaultImportDevKindLabel"), color = p.mute, fontSize = PebbleFont.caption)
                                OutlinedButton(onClick = { devFormatMenuOpen = true }, modifier = Modifier.fillMaxWidth()) {
                                    val curKey = devFormatOptions.firstOrNull { it.first == devFormat }?.second ?: "vaultImportFormatVault"
                                    Text(store.t(curKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f))
                                    Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute)
                                }
                                DropdownMenu(expanded = devFormatMenuOpen, onDismissRequest = { devFormatMenuOpen = false }) {
                                    devFormatOptions.forEach { (fmt, key) ->
                                        DropdownMenuItem(text = { Text(store.t(key), fontSize = PebbleFont.body) }, onClick = { devFormat = fmt; devFormatMenuOpen = false; resetPreview() })
                                    }
                                }
                            }
                            if (devFormat == "dotenv") {
                                Text(store.t("vaultDotEnvModeLabel"), color = p.mute, fontSize = PebbleFont.caption)
                                val envModes = listOf("split" to store.t("vaultDotEnvSplit"), "group" to store.t("vaultDotEnvGroup"))
                                ai.pebble.android.ui.theme.PebbleSegmentedSelector(options = envModes, selected = dotEnvMode, fontSize = PebbleFont.caption, onSelect = { dotEnvMode = it; resetPreview() })
                                if (dotEnvMode == "group") {
                                    OutlinedTextField(value = groupTitle, onValueChange = { groupTitle = it }, singleLine = true, label = { Text(store.t("vaultFieldTitle"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                                }
                            } else {
                                OutlinedTextField(value = passphrase, onValueChange = { passphrase = it; resetPreview() }, singleLine = true, visualTransformation = PasswordVisualTransformation(), label = { Text(store.t("vaultImportPassphrase"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth())
                            }
                            FilledTonalButton(onClick = { openDocLauncher.launch(arrayOf("*/*")) }, enabled = !busy) {
                                Text(text = filename.ifBlank { store.t("vaultImportFileBtn") }, fontSize = PebbleFont.caption)
                            }
                        }
                    }
                }

                if (!useBrowserDirect && (showPaste || tab == VaultImportSourceTab.DEVELOPER)) {
                    OutlinedTextField(
                        value = content,
                        onValueChange = { content = it; resetPreview() },
                        minLines = 4,
                        maxLines = 8,
                        placeholder = { Text(store.t("vaultImportContentPh"), fontSize = PebbleFont.secondary, color = p.mute) },
                        textStyle = TextStyle(color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont),
                        colors = pebbleFieldColors(),
                        modifier = Modifier.fillMaxWidth(),
                    )
                }

                Text(store.t("vaultConflictLabel"), color = p.mute, fontSize = PebbleFont.caption)
                val conflictModes = listOf(
                    "merge" to store.t("vaultConflictMerge"),
                    "skip" to store.t("vaultConflictSkip"),
                    "overwrite" to store.t("vaultConflictOverwrite"),
                    "duplicate" to store.t("vaultConflictDuplicate"),
                )
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    conflictModes.forEach { (m, label) ->
                        FilterChip(
                            selected = onConflict == m,
                            onClick = { onConflict = m; resetPreview() },
                            label = { Text(text = label, fontSize = PebbleFont.caption) },
                            colors = FilterChipDefaults.filterChipColors(selectedContainerColor = p.sel, selectedLabelColor = p.text, labelColor = p.text2),
                        )
                    }
                }
                Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Text(store.t("vaultImportRequireConfirm"), color = p.text, fontSize = PebbleFont.body)
                        Text(store.t("vaultImportRequireConfirmDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                    PebbleSwitch(checked = requireConfirm, onCheckedChange = { requireConfirm = it })
                }
            }

            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) {
                if (preview != null) {
                    TextButton(onClick = { resetPreview() }, enabled = !busy && !pinBusy) {
                        Text(store.t("vaultImportBackToEdit"), color = p.text2, fontSize = PebbleFont.secondary)
                    }
                } else {
                    TextButton(onClick = onDismiss, enabled = !busy && !pinBusy) {
                        Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary)
                    }
                }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = {
                        when {
                            preview != null -> {
                                if (previewMode == "browser") runBrowserImport(dryRun = false)
                                else runFileImport(dryRun = false)
                            }
                            useBrowserDirect -> runBrowserImport(dryRun = true)
                            else -> runFileImport(dryRun = true)
                        }
                    },
                    enabled = canRunPrimary,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    LoadingContent(loading = busy, color = p.onAccent) {
                        Text(
                            text = when {
                                preview != null -> store.t("vaultApplyImportBtn", mapOf("count" to (preview?.total ?: 0)))
                                useBrowserDirect -> store.t("vaultImportBrowserScanBtn")
                                else -> store.t("vaultPreviewBtn")
                            },
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.SemiBold,
                        )
                    }
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }

    val pinReq = pendingPinBrowserReq
    if (pinReq != null) {
        OwnerPinFallbackDialog(
            lang = store.resolvedLang,
            cancelText = store.t("cancel"),
            busy = pinBusy,
            errorMessage = pinError,
            onDismiss = {
                pendingPinBrowserReq = null
                pinError = ""
                pinBusy = false
            },
            onSubmit = { pin ->
                if (pinBusy) return@OwnerPinFallbackDialog
                pinBusy = true
                pinError = ""
                scope.launch {
                    try {
                        val bRes = store.importVaultFromBrowser(
                            pinReq,
                            ownerAuthHeaders = OwnerAuthCredentials.HostPin(pin).toHeaders(),
                        )
                        pendingPinBrowserReq = null
                        pinError = ""
                        browserScanSummary = Triple(
                            bRes.scannedRows,
                            bRes.decryptedRows,
                            bRes.skippedEmpty + bRes.decryptFailed + bRes.appBoundSkipped,
                        )
                        if (pinReq.dryRun == true) {
                            preview = bRes.toImportResult()
                            previewMode = "browser"
                        } else {
                            onImported(bRes.toImportResult())
                        }
                    } catch (ce: CancellationException) {
                        throw ce
                    } catch (err: Throwable) {
                        val code = (err as? HubException)?.code.orEmpty()
                        val msg = formatBrowserThrowable(err)
                        if (OwnerAuthProtocol.isPinFallbackCode(code)) {
                            pinError = msg
                        } else {
                            pendingPinBrowserReq = null
                            pinError = ""
                            formError = msg
                        }
                    } finally {
                        pinBusy = false
                    }
                }
            },
        )
    }
}
@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class) @Composable
private fun VaultExportBottomSheet(store: PebbleStore, onDismiss: () -> Unit, onExportReady: (VaultExportResult) -> Unit) {
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true); var format by remember { mutableStateOf("pebble_vault") }; var mode by remember { mutableStateOf("cluster_kem") }; var passphrase by remember { mutableStateOf("") }; var busy by remember { mutableStateOf(false) }; var formError by remember { mutableStateOf("") }; var formatMenuOpen by remember { mutableStateOf(false) }; val canExport = !busy && !(format == "pebble_vault" && mode == "passphrase" && passphrase.isBlank())
    var pendingPinExportReq by remember { mutableStateOf<VaultExportRequest?>(null) }
    var pinError by remember { mutableStateOf("") }
    var pinBusy by remember { mutableStateOf(false) }
    val authenticator = remember(context) { OwnerAuthPromptHelper.defaultAuthenticator(context) }

    ModalBottomSheet(onDismissRequest = { if (!busy && !pinBusy) onDismiss() }, sheetState = sheetState, containerColor = p.card) {
        Column(modifier = Modifier .fillMaxWidth() .verticalScroll(rememberScrollState()) .navigationBarsPadding() .imePadding() .padding(horizontal = 20.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) { Unit;
            Text(text = store.t("vaultExportTitle"), color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold); if (formError.isNotEmpty()) { StatusTextBanner(text = formError, error = true) }; val formatOptions = listOf("pebble_vault" to "vaultExportFormatVault", "cxf" to "vaultExportFormatCxf", "csv" to "vaultExportFormatCsv", "dotenv" to "vaultExportFormatDotEnv")
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(store.t("vaultExportFormatLabel"), color = p.mute, fontSize = PebbleFont.caption)
                OutlinedButton(onClick = { formatMenuOpen = true }, modifier = Modifier.fillMaxWidth()) { Unit; val curKey = formatOptions.firstOrNull { it.first == format }?.second ?: "vaultExportFormatVault"; Text(store.t(curKey), color = p.text, fontSize = PebbleFont.body, modifier = Modifier.weight(1f)); Icon(painterResource(PebbleIcons.ArrowDropDown), contentDescription = null, tint = p.mute) }
                DropdownMenu(expanded = formatMenuOpen, onDismissRequest = { formatMenuOpen = false }) {
                    formatOptions.forEach { (fmt, key) -> DropdownMenuItem(text = { Text(store.t(key), fontSize = PebbleFont.body) }, onClick = { format = fmt; formatMenuOpen = false })
                    }
                }
            }
            if (format == "pebble_vault") { Text(store.t("vaultExportModeLabel"), color = p.mute, fontSize = PebbleFont.caption); Column(verticalArrangement = Arrangement.spacedBy(6.dp)) { listOf("cluster_kem" to "vaultExportModeCluster", "passphrase" to "vaultExportModePassphrase", "plain" to "vaultExportModePlain").forEach { (m, key) -> FilterChip(selected = mode == m, onClick = { mode = m }, label = { Text(store.t(key), fontSize = PebbleFont.caption) }, colors = FilterChipDefaults.filterChipColors(selectedContainerColor = p.sel, selectedLabelColor = p.text, labelColor = p.text2)) } }; if (mode == "passphrase") { OutlinedTextField(value = passphrase, onValueChange = { passphrase = it }, singleLine = true, visualTransformation = PasswordVisualTransformation(), label = { Text(store.t("vaultExportPassphrasePh"), fontSize = PebbleFont.caption) }, textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont), colors = pebbleFieldColors(), modifier = Modifier.fillMaxWidth()) }; if (mode == "plain") { Text(text = store.t("vaultExportPlainWarn"), color = p.busyInk, fontSize = PebbleFont.caption) } }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End, verticalAlignment = Alignment.CenterVertically) { Unit;
                TextButton(onClick = onDismiss, enabled = !busy && !pinBusy) { Text(store.t("cancel"), color = p.text2, fontSize = PebbleFont.secondary) }
                Spacer(Modifier.size(8.dp))
                Button(
                    onClick = {
                        if (!canExport || pinBusy) return@Button
                        busy = true
                        formError = ""
                        val req = VaultExportRequest(
                            format = format,
                            mode = if (format == "pebble_vault") mode else null,
                            passphrase = if (format == "pebble_vault" && mode == "passphrase") passphrase else null,
                        )
                        val promptTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_prompt_title)
                        val promptSubtitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_reason_vault_export)
                        val cancelLabel = store.t("cancel")
                        scope.launch {
                            try {
                                when (
                                    val res = executeWithPlanAOwnerAuth(
                                        action = OwnerAuthProtocol.ACTION_VAULT_EXPORT,
                                        title = promptTitle,
                                        subtitle = promptSubtitle,
                                        cancelLabel = cancelLabel,
                                        authenticator = authenticator,
                                        localErrorMessage = { OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, it) },
                                        throwableErrorMessage = { OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, it, store.t("opFailed")) },
                                    ) { headers ->
                                        store.exportVaultItems(req, ownerAuthHeaders = headers)
                                    }
                                ) {
                                    is OwnerAuthExecutionResult.Success -> onExportReady(res.value)
                                    is OwnerAuthExecutionResult.NeedsPinFallback -> {
                                        pendingPinExportReq = req
                                        pinError = res.message
                                    }
                                    is OwnerAuthExecutionResult.Failed -> {
                                        formError = res.message
                                    }
                                }
                            } catch (ce: CancellationException) {
                                throw ce
                            } finally {
                                busy = false
                            }
                        }
                    },
                    enabled = canExport && !pinBusy,
                    colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
                ) {
                    LoadingContent(loading = busy, color = p.onAccent) {
                        Text(text = store.t("vaultExportDownloadBtn"), fontSize = PebbleFont.secondary, fontWeight = FontWeight.SemiBold)
                    }
                }
            }
            Spacer(Modifier.height(8.dp))
        }
    }
    val pinReq = pendingPinExportReq
    if (pinReq != null) {
        OwnerPinFallbackDialog(
            lang = store.resolvedLang,
            cancelText = store.t("cancel"),
            busy = pinBusy,
            errorMessage = pinError,
            onDismiss = {
                pendingPinExportReq = null
                pinError = ""
                pinBusy = false
            },
            onSubmit = { pin ->
                if (pinBusy) return@OwnerPinFallbackDialog
                pinBusy = true
                pinError = ""
                scope.launch {
                    try {
                        val exported = store.exportVaultItems(
                            pinReq,
                            ownerAuthHeaders = OwnerAuthCredentials.HostPin(pin).toHeaders(),
                        )
                        pendingPinExportReq = null
                        pinError = ""
                        onExportReady(exported)
                    } catch (ce: CancellationException) {
                        throw ce
                    } catch (err: Throwable) {
                        val code = (err as? HubException)?.code.orEmpty()
                        val msg = OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
                        if (OwnerAuthProtocol.isPinFallbackCode(code)) {
                            pinError = msg
                        } else {
                            pendingPinExportReq = null
                            pinError = ""
                            formError = msg
                        }
                    } finally {
                        pinBusy = false
                    }
                }
            },
        )
    }
}

@Composable
internal fun HostVaultBridgeSection(
    store: PebbleStore,
    peerId: String?,
    readOnly: Boolean = false,
    onError: (String) -> Unit,
    onSaved: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val isSelf = peerId.isNullOrBlank() || peerId == store.effectiveSelfHostId
    var status by remember(peerId) { mutableStateOf(if (isSelf) store.vaultStatus else null) }
    var configBusy by remember(peerId) { mutableStateOf(false) }
    var installingAgent by remember(peerId) { mutableStateOf(false) }
    var agentInstallInfo by remember(peerId) { mutableStateOf<VaultInstallAgentResult?>(null) }
    var pendingPinConfigUpdate by remember(peerId) { mutableStateOf<Pair<Boolean?, Boolean?>?>(null) }
    var pinError by remember(peerId) { mutableStateOf("") }
    var pinBusy by remember(peerId) { mutableStateOf(false) }
    val authenticator = remember(context) { OwnerAuthPromptHelper.defaultAuthenticator(context) }

    LaunchedEffect(peerId, store.isConnected) {
        if (!store.isConnected || !store.supports("vault")) return@LaunchedEffect
        runCatching { store.fetchVaultStatus(peerId) }
            .onSuccess { status = it }
    }

    if (!store.supports("vault")) return

    val activeStatus = if (isSelf) (status ?: store.vaultStatus) else status

    fun submitVaultConfigChange(externalAgentEnabled: Boolean? = null, sshAgentSockEnabled: Boolean? = null) {
        if (readOnly || configBusy || pinBusy) return
        configBusy = true
        onError("")
        val promptTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_prompt_title)
        val promptSubtitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_reason_vault_config)
        val cancelLabel = store.t("cancel")
        scope.launch {
            try {
                when (
                    val res = executeWithPlanAOwnerAuth(
                        action = OwnerAuthProtocol.ACTION_VAULT_CONFIG,
                        title = promptTitle,
                        subtitle = promptSubtitle,
                        cancelLabel = cancelLabel,
                        authenticator = authenticator,
                        localErrorMessage = { OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, it) },
                        throwableErrorMessage = { OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, it, store.t("opFailed")) },
                    ) { headers ->
                        store.updateVaultConfig(
                            externalAgentEnabled = externalAgentEnabled,
                            sshAgentSockEnabled = sshAgentSockEnabled,
                            peerId = peerId,
                            ownerAuthHeaders = headers,
                        )
                    }
                ) {
                    is OwnerAuthExecutionResult.Success -> {
                        status = res.value
                    }
                    is OwnerAuthExecutionResult.NeedsPinFallback -> {
                        pendingPinConfigUpdate = externalAgentEnabled to sshAgentSockEnabled
                        pinError = res.message
                    }
                    is OwnerAuthExecutionResult.Failed -> {
                        onError(res.message)
                    }
                }
            } catch (ce: CancellationException) {
                throw ce
            } finally {
                configBusy = false
            }
        }
    }

    SectionHeader(store.t("vaultExternalTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("vaultExternalToggle"), color = p.text, fontSize = PebbleFont.body)
                    Text(store.t("vaultExternalToggleDesc"), color = p.mute, fontSize = PebbleFont.caption)
                }
                PebbleSwitch(
                    checked = activeStatus?.externalAgentEnabled ?: true,
                    enabled = !readOnly && !configBusy && !pinBusy,
                    onCheckedChange = { enabled ->
                        submitVaultConfigChange(externalAgentEnabled = enabled)
                    },
                )
            }
            CardDivider()
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(store.t("vaultSshAgentToggle"), color = p.text, fontSize = PebbleFont.body)
                    val sockPath = activeStatus?.sshAgentSockPath
                    if (!sockPath.isNullOrBlank() && activeStatus.sshAgentSockEnabled == true) {
                        Text(text = "SSH_AUTH_SOCK=$sockPath", color = p.mute, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                    } else {
                        Text(store.t("vaultSshAgentDesc"), color = p.mute, fontSize = PebbleFont.caption)
                    }
                }
                PebbleSwitch(
                    checked = activeStatus?.sshAgentSockEnabled ?: false,
                    enabled = !readOnly && !configBusy && !pinBusy,
                    onCheckedChange = { enabled ->
                        submitVaultConfigChange(sshAgentSockEnabled = enabled)
                    },
                )
            }
            CardDivider()
            FilledTonalButton(
                onClick = {
                    if (installingAgent) return@FilledTonalButton
                    installingAgent = true
                    scope.launch {
                        runCatching { store.installVaultExternalAgent(peerId = peerId) }
                            .onSuccess { res ->
                                agentInstallInfo = res
                                onError("")
                                onSaved(store.t("vaultInstallAgentDone"))
                            }
                            .onFailure { onError(it.message ?: "") }
                        installingAgent = false
                    }
                },
                enabled = !readOnly && !installingAgent,
            ) {
                LoadingContent(loading = installingAgent, color = p.text) {
                    Text(store.t("vaultInstallAgentBtn"), fontSize = PebbleFont.secondary)
                }
            }
            agentInstallInfo?.let { info ->
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(PebbleDimens.rowShape)
                        .background(p.s1)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            text = store.t("vaultMcpSnippetLabel"),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            modifier = Modifier.weight(1f),
                        )
                        TextButton(onClick = {
                            if (info.mcpConfigJson.isNotEmpty()) {
                                copyToClipboard(context, info.mcpConfigJson)
                                onSaved(store.t("copied"))
                            }
                        }) {
                            Text(store.t("copy"), fontSize = PebbleFont.caption, color = p.text)
                        }
                    }
                    SelectionContainer {
                        Text(text = info.mcpConfigJson, color = p.text, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                    }
                }
            }
        }
    }
    Text(
        text = store.t("vaultExternalDesc"),
        color = p.mute,
        fontSize = PebbleFont.caption,
        lineHeight = PebbleFont.caption * 1.4f,
        modifier = Modifier.padding(horizontal = 14.dp, vertical = 2.dp),
    )
    val pinConfig = pendingPinConfigUpdate
    if (pinConfig != null) {
        OwnerPinFallbackDialog(
            lang = store.resolvedLang,
            cancelText = store.t("cancel"),
            busy = pinBusy,
            errorMessage = pinError,
            onDismiss = {
                pendingPinConfigUpdate = null
                pinError = ""
                pinBusy = false
            },
            onSubmit = { pin ->
                if (pinBusy) return@OwnerPinFallbackDialog
                pinBusy = true
                pinError = ""
                scope.launch {
                    try {
                        val updated = store.updateVaultConfig(
                            externalAgentEnabled = pinConfig.first,
                            sshAgentSockEnabled = pinConfig.second,
                            peerId = peerId,
                            ownerAuthHeaders = OwnerAuthCredentials.HostPin(pin).toHeaders(),
                        )
                        status = updated
                        pendingPinConfigUpdate = null
                        pinError = ""
                    } catch (ce: CancellationException) {
                        throw ce
                    } catch (err: Throwable) {
                        val code = (err as? HubException)?.code.orEmpty()
                        val msg = OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
                        if (OwnerAuthProtocol.isPinFallbackCode(code)) {
                            pinError = msg
                        } else {
                            pendingPinConfigUpdate = null
                            pinError = ""
                            onError(msg)
                        }
                    } finally {
                        pinBusy = false
                    }
                }
            },
        )
    }
}
