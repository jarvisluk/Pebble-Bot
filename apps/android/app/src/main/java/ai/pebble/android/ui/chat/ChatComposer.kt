package ai.pebble.android.ui.chat
import android.graphics.Bitmap; import android.graphics.BitmapFactory; import android.net.Uri; import androidx.compose.animation.AnimatedVisibility; import androidx.compose.animation.expandVertically; import androidx.compose.animation.fadeIn; import androidx.compose.animation.fadeOut; import androidx.compose.animation.shrinkVertically; import androidx.compose.foundation.BorderStroke; import androidx.compose.foundation.Canvas; import androidx.compose.foundation.ExperimentalFoundationApi; import androidx.compose.foundation.Image; import androidx.compose.foundation.background; import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.content.ReceiveContentListener; import androidx.compose.foundation.content.consume; import androidx.compose.foundation.content.contentReceiver; import androidx.compose.foundation.horizontalScroll; import androidx.compose.foundation.interaction.MutableInteractionSource; import androidx.compose.foundation.layout.Arrangement; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.BoxScope; import androidx.compose.foundation.layout.Column; import androidx.compose.foundation.layout.PaddingValues; import androidx.compose.foundation.layout.Row; import androidx.compose.foundation.layout.fillMaxWidth; import androidx.compose.foundation.layout.heightIn; import androidx.compose.foundation.layout.offset; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.layout.size; import androidx.compose.foundation.layout.widthIn; import androidx.compose.foundation.lazy.LazyColumn; import androidx.compose.foundation.lazy.itemsIndexed; import androidx.compose.foundation.rememberScrollState; import androidx.compose.foundation.shape.CircleShape; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.foundation.text.BasicTextField; import androidx.compose.foundation.text.input.InputTransformation; import androidx.compose.foundation.text.input.TextFieldLineLimits; import androidx.compose.foundation.text.input.TextFieldState
import androidx.compose.material3.ButtonDefaults; import androidx.compose.material3.CircularProgressIndicator; import androidx.compose.material3.DropdownMenu; import androidx.compose.material3.DropdownMenuItem; import androidx.compose.material3.FilledIconButton; import androidx.compose.material3.FilledTonalButton; import androidx.compose.material3.OutlinedButton; import androidx.compose.material3.HorizontalDivider; import androidx.compose.material3.Icon; import androidx.compose.material3.IconButton
import androidx.compose.material3.IconButtonDefaults; import androidx.compose.material3.LocalTextStyle; import androidx.compose.material3.Surface; import androidx.compose.material3.Text; import androidx.compose.material3.TextButton; import androidx.compose.runtime.Composable; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.derivedStateOf; import androidx.compose.runtime.produceState; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.rememberUpdatedState; import androidx.compose.runtime.setValue; import androidx.compose.ui.Alignment; import androidx.compose.ui.Modifier; import androidx.compose.ui.layout.onSizeChanged; import androidx.compose.ui.draw.clip; import androidx.compose.ui.draw.shadow; import androidx.compose.ui.focus.FocusRequester; import androidx.compose.ui.focus.focusRequester; import androidx.compose.ui.focus.onFocusChanged; import androidx.compose.ui.geometry.Offset; import androidx.compose.ui.geometry.Size; import androidx.compose.ui.graphics.Color; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.graphics.SolidColor; import androidx.compose.ui.graphics.StrokeCap; import androidx.compose.ui.graphics.asImageBitmap; import kotlinx.coroutines.Dispatchers; import kotlinx.coroutines.withContext; import androidx.compose.ui.graphics.drawscope.Stroke; import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import android.Manifest; import android.content.Intent; import android.content.pm.PackageManager; import android.net.Uri as AndroidUri; import android.provider.Settings; import androidx.activity.compose.rememberLauncherForActivityResult; import androidx.activity.result.contract.ActivityResultContracts; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.collectAsState; import androidx.core.content.ContextCompat; import androidx.compose.ui.platform.LocalDensity; import androidx.compose.ui.input.pointer.positionChange; import ai.pebble.android.voice.CustomApiSpeechEngine; import ai.pebble.android.voice.LocalOnDeviceSpeechEngine; import ai.pebble.android.voice.PendingVoiceRecordingStore; import ai.pebble.android.voice.SystemSpeechEngine; import ai.pebble.android.voice.VoiceDraftPolishAnchor; import ai.pebble.android.voice.VoiceHoldGestureStateMachine; import ai.pebble.android.voice.VoiceInputController; import ai.pebble.android.voice.VoiceInputUiState; import ai.pebble.android.voice.VoiceModelManager; import ai.pebble.android.voice.VoiceRecordingHud; import ai.pebble.android.voice.VoiceRecordingMode; import ai.pebble.android.voice.VoiceSettingsStore; import ai.pebble.android.voice.customVocabularyTerms; import ai.pebble.android.voice.mergeVoiceHotwords; import ai.pebble.android.voice.voiceErrorI18nKey
import androidx.compose.ui.layout.ContentScale; import androidx.compose.ui.layout.SubcomposeLayout; import androidx.compose.ui.layout.onSizeChanged; import androidx.compose.ui.unit.Constraints; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.platform.LocalHapticFeedback; import androidx.compose.ui.platform.LocalSoftwareKeyboardController; import androidx.compose.ui.platform.LocalView; import androidx.compose.ui.platform.LocalViewConfiguration; import androidx.compose.ui.platform.testTag; import androidx.compose.ui.res.painterResource; import androidx.compose.ui.semantics.contentDescription; import androidx.compose.ui.semantics.semantics; import androidx.compose.ui.semantics.stateDescription; import androidx.compose.ui.text.TextStyle; import androidx.compose.ui.text.font.FontWeight; import androidx.compose.ui.text.style.TextOverflow; import androidx.compose.ui.unit.dp; import ai.pebble.android.data.BotStatus; import ai.pebble.android.data.ContextFillLevel; import ai.pebble.android.data.MentionCandidate; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.PendingAttachment; import ai.pebble.android.data.SlashCommandItem; import ai.pebble.android.data.computeContextFillState; import ai.pebble.android.data.formatCompactModelLabelWithLogo; import ai.pebble.android.data.resolveEffectiveBotHarness; import ai.pebble.android.data.resolveEffectiveBotModel; import ai.pebble.android.data.splitCompactModelDisplay; import ai.pebble.android.ui.theme.BotAccent; import ai.pebble.android.ui.theme.HarnessIcon; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.MonoFont; import ai.pebble.android.ui.theme.PebbleDimens; import ai.pebble.android.ui.theme.PebbleFont; import ai.pebble.android.ui.theme.PebbleIcons; import ai.pebble.android.ui.theme.scaledIconDp
import androidx.compose.ui.input.key.Key; import androidx.compose.ui.input.key.KeyEventType; import androidx.compose.ui.input.key.isAltPressed; import androidx.compose.ui.input.key.isCtrlPressed; import androidx.compose.ui.input.key.isMetaPressed; import androidx.compose.ui.input.key.isShiftPressed; import androidx.compose.ui.input.key.key; import androidx.compose.ui.input.key.onPreviewKeyEvent; import androidx.compose.ui.input.key.type; import androidx.compose.ui.input.pointer.PointerEventPass; import androidx.compose.ui.input.pointer.PointerEventType; import androidx.compose.ui.input.pointer.PointerType; import androidx.compose.ui.input.pointer.isPrimaryPressed; import androidx.compose.ui.input.pointer.isSecondaryPressed; import androidx.compose.ui.input.pointer.pointerInput; import kotlinx.coroutines.delay; import kotlinx.coroutines.launch; import ai.pebble.android.data.QueuedItem; import ai.pebble.android.ui.theme.TagPill; import ai.pebble.android.ui.theme.bottomFadeScrim; import kotlin.math.abs; import kotlin.math.hypot

private val IMMEDIATE_SLASH_COMMANDS = setOf("status", "bots", "reset", "new", "compact", "clear", "cost", "context")
private val IMMEDIATE_SLASH_DRAFT_COMMANDS = setOf("status", "reset", "clear", "bots", "mode", "project", "ripple")
internal const val COMPOSER_INPUT_MIN_HEIGHT_DP = 48
internal const val COMPOSER_INPUT_MAX_LINES = 6
internal const val COMPOSER_GHOST_MAX_LINES = 4
internal const val COMPOSER_INPUT_START_PAD_DP = 14
internal const val COMPOSER_INPUT_END_PAD_DP = 14
internal const val COMPOSER_INPUT_GHOST_END_PAD_DP = 4
internal const val COMPOSER_INPUT_TOP_PAD_DP = 12
internal const val COMPOSER_INPUT_BOTTOM_PAD_DP = 6
internal const val COMPOSER_TEXT_LINE_HEIGHT_MULTIPLIER = 1.45f

internal fun isImmediateSlashDraft(raw: CharSequence): Boolean {
    val trimmed = raw.toString().trimStart()
    if (!trimmed.startsWith("/")) return false
    val rest = trimmed.drop(1)
    val cmd = rest.takeWhile { !it.isWhitespace() }.lowercase()
    if (cmd == "new") {
        return rest.drop(cmd.length).isBlank()
    }
    return cmd in IMMEDIATE_SLASH_DRAFT_COMMANDS
}
internal fun resolveComposerThinkingLabel(
    compactThinkingLevel: String?,
    modelOptions: Map<String, String>?,
    translate: (String) -> String,
    descriptors: List<ai.pebble.android.data.ModelOptionDescriptor>? = null,
): String? {
    val compact = compactThinkingLevel?.trim()
    if (!compact.isNullOrEmpty()) {
        return ai.pebble.android.data.formatThinkingLevelLabel(compact, translate = translate)
    }
    val raw = ai.pebble.android.data.resolveActiveThinkingOption(modelOptions, descriptors) ?: return null
    return ai.pebble.android.data.formatThinkingLevelLabel(raw, translate = translate)
}

@OptIn(ExperimentalFoundationApi::class) @Composable
internal fun BoxScope.ChatComposer(
    store: PebbleStore, botId: String, bot: BotStatus?, botName: String, pal: BotAccent, compact: Boolean, inDesktopSidebar: Boolean, textFieldState: TextFieldState, sending: Boolean, showStop: Boolean, slashQuery: String?, filteredCommands: List<SlashCommandItem>, activeMentionRange: Pair<IntRange, String>?, mentions: List<MentionCandidate>, pendingAttachments: List<PendingAttachment>, onUpdateInput: (String) -> Unit, onDismissAutocomplete: () -> Unit, onRemoveAttachment: (String) -> Unit, onRetryAttachment: ((String) -> Unit)? = null, onPickPhotos: () -> Unit, onPickFiles: () -> Unit, onAttachImages: ((List<Uri>) -> Unit)? = null, onInterrupt: () -> Unit, onSubmit: (String?) -> Unit, onError: (String) -> Unit, topDock: (@Composable () -> Unit)? = null, placeholderOverride: String? = null, openSettingsTrigger: Int = 0, running: Boolean = bot?.isBusy == true || bot?.compacting == true, supportsSteer: Boolean = bot?.supportsSteer == true, queueHeld: Boolean = bot?.queueHeld == true, queuedCount: Int = (bot?.queued ?: 0).coerceAtLeast(0), queuedItems: List<QueuedItem> = bot?.queuedItems.orEmpty(), onResumeQueue: (suspend () -> Unit)? = null, onSteerQueueItem: (suspend (Long) -> Unit)? = null, onEditQueueItem: (suspend (Long, String) -> Unit)? = null, onDeleteQueueItem: (suspend (Long) -> Unit)? = null, onCustomUpdateRuntime: (suspend (Map<String, Any?>) -> Unit)? = null, onPasteUris: ((List<Uri>) -> Unit)? = null, showContextRing: Boolean = true, onHeightPxChanged: ((Int) -> Unit)? = null,
    replyTo: ai.pebble.android.data.MessageReplyTo? = null, onCancelReply: (() -> Unit)? = null,
    pendingForward: ai.pebble.android.data.PendingForward? = null, onCancelForward: (() -> Unit)? = null,
    wakeupTargetKind: String = "bot", wakeupTargetId: String = botId,
    contextBotId: String = botId, onCompactNow: (suspend () -> Unit)? = null, allowRotate: Boolean = true,
    allowComposerPrediction: Boolean = false,
    onOpenModelsSettings: (() -> Unit)? = null,
    onPasteLongText: ((String) -> Unit)? = null,
    onPreviewAttachment: ((PendingAttachment) -> Unit)? = null,
    onCopyImageAttachment: ((PendingAttachment) -> Unit)? = null,
    onCutImageAttachment: ((PendingAttachment) -> Unit)? = null,
    draftKey: String = "",
    uploadBotId: String = botId,
    voiceControllerOverride: VoiceInputController? = null
) {
    val p = LocalPalette.current; val context = LocalContext.current; val hostView = LocalView.current; val viewConfig = LocalViewConfiguration.current; val scope = rememberCoroutineScope(); var attachMenuOpen by remember(botId) { mutableStateOf(false) }; var canPasteClipboard by remember(botId) { mutableStateOf(false) }; var chatSettingsOpen by remember(botId) { mutableStateOf(false) }; var wakeupSheetOpen by remember(botId) { mutableStateOf(false) }; var sendModeMenuOpen by remember(botId) { mutableStateOf(false) }; var stopGuardActive by remember(botId) { mutableStateOf(false) }; var prevShowStop by remember(botId) { mutableStateOf(showStop) }; var selectedImageAttachmentId by remember(botId) { mutableStateOf<String?>(null) }; var menuImageAttachmentId by remember(botId) { mutableStateOf<String?>(null) }
    val pendingAttachmentIds = remember(pendingAttachments) { pendingAttachments.map { it.id } }
    val imageAttachmentIds = remember(pendingAttachments) {
        val ids = HashSet<String>(pendingAttachments.size)
        for (att in pendingAttachments) {
            if (att.isImage) ids.add(att.id)
        }
        ids
    }
    val imageIndexById = remember(pendingAttachments) {
        val map = HashMap<String, Int>(pendingAttachments.size)
        var nextIdx = 1
        for (att in pendingAttachments) {
            if (att.isImage) {
                map[att.id] = nextIdx++
            }
        }
        map
    }
    LaunchedEffect(pendingAttachmentIds) {
        if (selectedImageAttachmentId != null && selectedImageAttachmentId !in imageAttachmentIds) {
            selectedImageAttachmentId = null
        }
        if (menuImageAttachmentId != null && menuImageAttachmentId !in imageAttachmentIds) {
            menuImageAttachmentId = null
        }
    }
    LaunchedEffect(showStop) { if (showStop && !prevShowStop) { stopGuardActive = true; delay(500); stopGuardActive = false } else if (!showStop) { stopGuardActive = false }; prevShowStop = showStop }
    LaunchedEffect(openSettingsTrigger) { if (openSettingsTrigger > 0) { chatSettingsOpen = true } }
    val showSlashAC = slashQuery != null && filteredCommands.isNotEmpty(); val showMentionAC = activeMentionRange != null && mentions.isNotEmpty()
    val hasText by remember(textFieldState) { derivedStateOf { textFieldState.text.isNotBlank() } }
    val isSlashDraft by remember(textFieldState, pendingForward) { derivedStateOf { pendingForward == null && textFieldState.text.trimStart().startsWith("/") } }
    val isImmediateSlashDraft by remember(textFieldState, pendingForward) {
        derivedStateOf { pendingForward == null && isImmediateSlashDraft(textFieldState.text) }
    }
    val sendableAtts = remember(pendingAttachments) { ai.pebble.android.data.sendableAttachments(pendingAttachments) }; val hasContent = hasText || sendableAtts.isNotEmpty() || pendingForward != null; val hasUploading = remember(pendingAttachments) { ai.pebble.android.data.hasBlockingAttachmentLoad(pendingAttachments) }; val effectiveHarness = resolveEffectiveBotHarness(bot, store.settings); val activePermMode = store.resolveEffectiveBotPermissionMode(bot, effectiveHarness); val rawEffectiveModel = resolveEffectiveBotModel(bot, store.settings); val fallbackModelLabel = store.harnessInfo(effectiveHarness)?.title?.takeIf { it.isNotBlank() } ?: effectiveHarness.takeIf { it.isNotEmpty() } ?: store.t("defaultModelLabel"); val activeCatalog = store.models[effectiveHarness]; val activeModelNames = store.modelNames[effectiveHarness]; val compactDisplay = remember(rawEffectiveModel, activeCatalog, fallbackModelLabel, activeModelNames) { splitCompactModelDisplay(rawEffectiveModel, activeCatalog, fallbackModelLabel, activeModelNames) }
    LaunchedEffect(effectiveHarness, rawEffectiveModel, store.isConnected, store.modelsGeneration) { if (effectiveHarness.isNotEmpty() && store.isConnected && rawEffectiveModel.isNotEmpty() && store.models[effectiveHarness].isNullOrEmpty()) { runCatching { store.loadModels(effectiveHarness) } } }
    if (chatSettingsOpen) { ChatSettingsSheet(store = store, botId = bot?.id ?: botId, bot = bot, pal = pal, onDismiss = { chatSettingsOpen = false }, onCustomSave = onCustomUpdateRuntime) }
    if (wakeupSheetOpen) {
        WakeupSheet(
            store = store,
            targetKind = wakeupTargetKind,
            targetId = wakeupTargetId,
            pal = pal,
            initialPrompt = textFieldState.text.toString().trim(),
            onDismiss = { wakeupSheetOpen = false },
        )
    }
    var pendingCameraUri by remember(botId) { mutableStateOf<Uri?>(null) }
    val latestOnAttachImages by rememberUpdatedState(onAttachImages ?: onPasteUris)
    val takePictureLauncher = rememberLauncherForActivityResult(ActivityResultContracts.TakePicture()) { captured ->
        val uri = pendingCameraUri
        pendingCameraUri = null
        if (captured && uri != null) {
            latestOnAttachImages?.invoke(listOf(uri))
        }
    }
    fun launchCameraAfterPermission() {
        val uri = createCameraCaptureUri(context)
        if (uri == null) {
            onError(store.t("attachCameraUnavailable"))
            return
        }
        pendingCameraUri = uri
        runCatching { takePictureLauncher.launch(uri) }.onFailure {
            pendingCameraUri = null
            onError(store.t("attachCameraUnavailable"))
        }
    }
    val cameraPermissionLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) {
            launchCameraAfterPermission()
        } else {
            onError(store.t("attachCameraPermissionDenied"))
        }
    }
    fun startCameraCapture() {
        if (!context.packageManager.hasSystemFeature(PackageManager.FEATURE_CAMERA_ANY)) {
            onError(store.t("attachCameraUnavailable"))
            return
        }
        val hasCameraPerm = ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
            PackageManager.PERMISSION_GRANTED
        if (hasCameraPerm) {
            launchCameraAfterPermission()
        } else {
            cameraPermissionLauncher.launch(Manifest.permission.CAMERA)
        }
    }
    if (attachMenuOpen) {
        AttachmentBottomSheet(
            store = store,
            pal = pal,
            canPasteClipboard = canPasteClipboard && onPasteUris != null,
            onDismiss = { attachMenuOpen = false },
            onPickPhotos = onPickPhotos,
            onTakePhoto = { startCameraCapture() },
            onAddRecentPhotos = { uris ->
                if (uris.isNotEmpty()) {
                    latestOnAttachImages?.invoke(uris)
                }
            },
            onPasteClipboard = {
                val uris = readClipboardUris(context)
                if (uris.isNotEmpty()) {
                    onPasteUris?.invoke(uris)
                }
            },
            onPickFiles = onPickFiles,
            onScheduleWakeup = { wakeupSheetOpen = true },
        )
    }
    val inputFocus = remember(botId) { FocusRequester() }; val keyboardController = LocalSoftwareKeyboardController.current
    val focusComposer = remember(inputFocus, keyboardController) { { runCatching { inputFocus.requestFocus() }; keyboardController?.show(); Unit } }
    var isInputFocused by remember(botId) { mutableStateOf(false) }
    val density = LocalDensity.current
    val cancelDragThresholdPx = remember(density) { with(density) { 64.dp.toPx() } }
    val tapSlopPx = remember(density) { with(density) { 24.dp.toPx() } }
    val voiceSettingsStore = remember(context) { VoiceSettingsStore.fromContext(context) }
    val voiceSettings by voiceSettingsStore.settings.collectAsState()
    LaunchedEffect(store.settings?.voicePrefs) {
        store.settings?.voicePrefs?.let { voiceSettingsStore.applySyncedPrefs(it) }
    }
    val voiceModelManager = remember(context) { VoiceModelManager.fromContext(context) }
    val latestOnUpdateInput by rememberUpdatedState(onUpdateInput)
    val latestOnSubmit by rememberUpdatedState(onSubmit)
    val latestTextFieldState by rememberUpdatedState(textFieldState)
    val latestStore by rememberUpdatedState(store)
    val latestBotName by rememberUpdatedState(botName)
    val voicePermissionLauncherHolder = remember { arrayOf<(() -> Unit)?>(null) }
    val voicePolishAnchorHolder = remember(botId) { arrayOf<VoiceDraftPolishAnchor?>(null) }
    val voiceController = voiceControllerOverride ?: remember(context, botId) {
        val sysEngine = SystemSpeechEngine(context)
        val pendingVoiceStore = PendingVoiceRecordingStore(context.cacheDir)
        val hubTranscribe: suspend (ByteArray, String, String, String, List<String>) -> String = { wavBytes, filename, mimeType, language, hotwords ->
            val res = latestStore.transcribeVoiceAudio(
                bytes = wavBytes,
                filename = filename,
                mimeType = mimeType,
                language = language,
                hotwords = hotwords,
            )
            if (res.fallbackUsed && !res.routePeerName.isNullOrBlank()) {
                onError(latestStore.t("voiceAsrBackupHostFallback", mapOf("peer" to res.routePeerName)))
            }
            res.text
        }
        VoiceInputController(
            settingsProvider = { voiceSettingsStore.current },
            systemEngine = sysEngine,
            localEngine = LocalOnDeviceSpeechEngine(
                modelManager = voiceModelManager,
                selectedModelIdProvider = { voiceSettingsStore.current.selectedLocalModelId },
            ),
            customApiEngine = CustomApiSpeechEngine(
                isConfiguredProvider = {
                    val asr = latestStore.settings?.voiceAsr
                    asr != null && (asr.available ?: asr.configured)
                },
                transcribeHandler = hubTranscribe,
            ),
            hasAudioPermission = {
                ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
            },
            onRequestAudioPermission = { voicePermissionLauncherHolder[0]?.invoke() },
            onCommitText = { text, autoSend ->
                val cur = latestTextFieldState.text.toString()
                val prefix = when {
                    cur.isBlank() -> ""
                    cur.endsWith(" ") || cur.endsWith("\n") -> ""
                    else -> " "
                }
                val insertStart = if (cur.isBlank()) 0 else cur.length + prefix.length
                val next = if (cur.isBlank()) text else "$cur$prefix$text"
                voicePolishAnchorHolder[0] = VoiceDraftPolishAnchor(insertionStartOffset = insertStart, rawText = text)
                latestOnUpdateInput(next)
                if (autoSend && next.isNotBlank()) {
                    voicePolishAnchorHolder[0] = null
                    latestOnSubmit(null)
                }
            },
            onPolishReplacement = { rawText, polishedText ->
                val anchor = voicePolishAnchorHolder[0]
                if (anchor != null && anchor.rawText == rawText) {
                    val cur = latestTextFieldState.text.toString()
                    val updated = VoiceDraftPolishAnchor.applyReplacement(cur, anchor, polishedText)
                    if (updated != null) {
                        voicePolishAnchorHolder[0] = null
                        latestOnUpdateInput(updated)
                    }
                }
            },
            fallbackNoticeText = { latestStore.t("voiceFallbackNotice") },
            customApiFallbackNoticeText = { latestStore.t("voiceAsrFallbackNotice") },
            hostOfflineFallbackNoticeText = { latestStore.t("voiceAsrHostOfflineFallback") },
            permissionRequiredText = { latestStore.t("voicePermissionRequired") },
            noSpeechText = { latestStore.t("voiceNoSpeechDetected") },
            polishTranscript = { text, language, hotwords ->
                val mergedHotwords = mergeVoiceHotwords(
                    custom = voiceSettingsStore.current.customVocabularyTerms(),
                    contextual = hotwords,
                )
                latestStore.polishVoiceTranscript(text, language, mergedHotwords).text
            },
            polishFallbackNoticeText = { latestStore.t("voicePolishFallbackNotice") },
            onPolishFallback = { notice -> onError(notice) },
            hotwordsProvider = {
                mergeVoiceHotwords(
                    custom = voiceSettingsStore.current.customVocabularyTerms(),
                    contextual = listOfNotNull(latestBotName.trim().takeIf { it.isNotEmpty() }),
                )
            },
            coroutineScope = scope,
            allowLegacyLocalEngine = false,
            pendingStore = pendingVoiceStore,
            retryCustomApiTranscribe = hubTranscribe,
            systemFileTranscriber = { wavFile, lang, hw -> sysEngine.transcribeAudioFile(wavFile, lang, hw) },
            isCustomApiHostOffline = { latestStore.settings?.voiceAsr?.hostOffline == true },
            isCustomApiConfiguredForSwitch = { latestStore.settings?.voiceAsr?.configured == true },
            errorMessageResolver = { code, _ -> latestStore.t(voiceErrorI18nKey(code)) },
            switchedToSystemHintText = { latestStore.t("voiceSwitchedToSystemHint") },
            onEngineModeChanged = { nextMode -> voiceSettingsStore.update { it.copy(engineMode = nextMode) } },
            onFallbackNotice = { notice -> onError(notice) },
        )
    }
    LaunchedEffect(voiceController) {
        voiceController.prewarmIfAuthorized()
    }
    val voicePermissionLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        voiceController.onPermissionResult(granted = granted, permanentlyDenied = !granted)
    }
    voicePermissionLauncherHolder[0] = { voicePermissionLauncher.launch(Manifest.permission.RECORD_AUDIO) }
    DisposableEffect(voiceController, voiceControllerOverride) {
        onDispose {
            if (voiceControllerOverride == null) {
                voiceController.release()
            }
        }
    }
    val voiceState by voiceController.state.collectAsState()
    val isVoicePolishingInBackground by voiceController.isPolishingInBackground.collectAsState()
    val voiceHaptic = LocalHapticFeedback.current
    val openAppSettings = remember(context) {
        {
            runCatching {
                context.startActivity(
                    Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS)
                        .setData(AndroidUri.fromParts("package", context.packageName, null)),
                )
            }
            Unit
        }
    }
    val latestOnPasteUris by rememberUpdatedState(onPasteUris)
    val latestOnPasteLongText by rememberUpdatedState(onPasteLongText)
    val receiveContentListener = remember(botId, context) {
        ReceiveContentListener { transferableContent ->
            val clip = transferableContent.clipEntry.clipData
            val uriHandler = latestOnPasteUris
            val longTextHandler = latestOnPasteLongText
            val uris = mutableListOf<Uri>()
            val longTexts = mutableListOf<String>()
            val consumedIndices = mutableSetOf<Int>()
            val existingDraftLen = latestTextFieldState.text.length
            for (i in 0 until clip.itemCount) {
                val item = clip.getItemAt(i)
                val uri = item.uri
                if (uri != null) {
                    if (uriHandler != null) {
                        uris.add(uri)
                        consumedIndices.add(i)
                    }
                } else if (longTextHandler != null) {
                    val pasted = item.text?.toString()
                        ?: runCatching { item.coerceToText(context)?.toString() }.getOrNull()
                    if (!pasted.isNullOrEmpty() && shouldConvertPastedText(pasted, existingDraftLen)) {
                        longTexts.add(pasted)
                        consumedIndices.add(i)
                    }
                }
            }
            if (consumedIndices.isEmpty()) {
                return@ReceiveContentListener transferableContent
            }
            if (uris.isNotEmpty()) {
                uriHandler?.invoke(uris)
            }
            if (longTexts.isNotEmpty()) {
                longTexts.forEach { longTextHandler?.invoke(it) }
            }
            var idx = 0
            transferableContent.consume {
                val shouldConsume = idx in consumedIndices
                idx += 1
                shouldConsume
            }
        }
    }
    val longPasteTransformation = remember(botId) {
        InputTransformation {
            val handler = latestOnPasteLongText ?: return@InputTransformation
            if (changes.changeCount != 1) return@InputTransformation
            val insertedRange = changes.getRange(0)
            val insertedLen = insertedRange.length
            if (insertedLen < PASTE_OVERFLOW_MIN_CHARS) return@InputTransformation
            val remainingOriginalLen = (length - insertedLen).coerceAtLeast(0)
            val insertedText = asCharSequence().subSequence(insertedRange.min, insertedRange.max).toString()
            if (shouldConvertPastedText(insertedText, remainingOriginalLen)) {
                revertAllChanges()
                handler(insertedText)
            }
        }
    }
    val hPad = chatHorizontalPadding(compact = compact, inDesktopSidebar = inDesktopSidebar)
    val latestOnCopyImage by rememberUpdatedState(onCopyImageAttachment)
    val latestOnCutImage by rememberUpdatedState(onCutImageAttachment)
    val latestPendingAttachments by rememberUpdatedState(pendingAttachments)
    Column(
        modifier = Modifier
            .align(Alignment.BottomCenter)
            .fillMaxWidth()
            .onPreviewKeyEvent { ev ->
                if (ev.type != KeyEventType.KeyDown || textFieldState.composition != null) return@onPreviewKeyEvent false
                val keyLower = when (ev.key) {
                    Key.C -> "c"
                    Key.X -> "x"
                    else -> ""
                }
                if (keyLower.isEmpty()) return@onPreviewKeyEvent false
                val validIds = latestPendingAttachments.filter { it.isImage }.map { it.id }
                val activeId = menuImageAttachmentId ?: selectedImageAttachmentId
                val resolved = resolveComposerImageShortcut(
                    selectedImageAttachmentId = activeId,
                    validImageAttachmentIds = validIds,
                    isInputFocused = isInputFocused && menuImageAttachmentId == null,
                    hasSelectedInputText = !textFieldState.selection.collapsed,
                    isPrimaryModifierPressed = ev.isCtrlPressed || ev.isMetaPressed,
                    isAltPressed = ev.isAltPressed,
                    isShiftPressed = ev.isShiftPressed,
                    keyLower = keyLower,
                ) ?: return@onPreviewKeyEvent false
                val target = latestPendingAttachments.firstOrNull { it.id == resolved.attachmentId && hasTransferableImageContent(it) }
                    ?: return@onPreviewKeyEvent false
                menuImageAttachmentId = null
                when (resolved.action) {
                    ComposerImageShortcutAction.COPY -> {
                        latestOnCopyImage?.invoke(target)
                        latestOnCopyImage != null
                    }
                    ComposerImageShortcutAction.CUT -> {
                        latestOnCutImage?.invoke(target)
                        latestOnCutImage != null
                    }
                }
            },
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        AnimatedVisibility(visible = showSlashAC || showMentionAC, enter = fadeIn() + expandVertically(expandFrom = Alignment.Bottom), exit = fadeOut() + shrinkVertically(shrinkTowards = Alignment.Bottom), modifier = Modifier .padding(horizontal = hPad, vertical = 4.dp) .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth()) {
            Surface(color = p.card, shape = RoundedCornerShape(16.dp), modifier = Modifier .fillMaxWidth() .heightIn(max = 220.dp) .border(0.5.dp, p.s2, RoundedCornerShape(16.dp)) .shadow(10.dp, RoundedCornerShape(16.dp))) {
                LazyColumn(contentPadding = PaddingValues(6.dp)) {
                    if (showSlashAC) {
                        itemsIndexed(filteredCommands.take(12), key = { _, c -> c.id }) { _, cmd -> Row(
                                modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp))
                                    .clickable {
                                        onDismissAutocomplete()
                                        onUpdateInput(
                                            if (cmd.name in IMMEDIATE_SLASH_COMMANDS && cmd.argumentHint.isNullOrEmpty()) { "/${cmd.name}" } else { "/${cmd.name} " },
                                        )
                                    }
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) { val hint = cmd.argumentHint?.takeIf { it.isNotEmpty() }?.let { " $it" }.orEmpty(); Text(text = "/${cmd.name}$hint", fontFamily = MonoFont, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, color = p.text); if (!cmd.description.isNullOrEmpty()) { Text(cmd.description, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) } }
                                TagPill(
                                    text = when (cmd.source) {
                                        "hub" -> store.t("cmdSourceHub")
                                        "skill" -> store.t("cmdSourceSkill")
                                        "workflow" -> store.t("cmdSourceWorkflow")
                                        else -> store.t("cmdSourceHarness")
                                    },
                                    bg = p.s1,
                                    fg = p.text2,
                                )
                            }
                        }
                    } else if (activeMentionRange != null) {
                        val range = activeMentionRange.first
                        val visibleMentions = mentions.take(12)
                        val collabMentions = visibleMentions.filter { it.kind != "file" }
                        val fileMentions = visibleMentions.filter { it.kind == "file" }
                        if (collabMentions.isNotEmpty()) {
                            item(key = "mention-group-collab") {
                                Text(
                                    text = store.t("mentionGroupCollab"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp),
                                )
                            }
                            itemsIndexed(collabMentions, key = { _, m -> m.id }) { _, item ->
                                val kindLbl = if (item.kind == "bot") store.t("mentionBot") else store.t("mentionAgent")
                                Row(
                                    modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp))
                                        .clickable {
                                            onDismissAutocomplete()
                                            val before = textFieldState.text.toString().substring(0, range.first)
                                            onUpdateInput("$before@${item.value} ")
                                        }
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(text = "@${item.value}", fontFamily = MonoFont, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, color = p.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        if (!item.description.isNullOrEmpty() && item.description != item.value) { Text(item.description, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                                    }
                                    TagPill(text = "$kindLbl \u00b7 ${store.t("mentionActionCollab")}", bg = p.s1, fg = p.text2)
                                }
                            }
                        }
                        if (fileMentions.isNotEmpty()) {
                            if (collabMentions.isNotEmpty()) {
                                item(key = "mention-group-sep") { HorizontalDivider(color = p.s2, modifier = Modifier.padding(horizontal = 10.dp, vertical = 4.dp)) }
                            }
                            item(key = "mention-group-files") {
                                Text(
                                    text = store.t("mentionGroupFiles"),
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp),
                                )
                            }
                            itemsIndexed(fileMentions, key = { _, m -> m.id }) { _, item ->
                                Row(
                                    modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp))
                                        .clickable {
                                            onDismissAutocomplete()
                                            val before = textFieldState.text.toString().substring(0, range.first)
                                            onUpdateInput("$before@${item.value} ")
                                        }
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Text(text = item.value, fontFamily = MonoFont, fontSize = PebbleFont.body, fontWeight = FontWeight.Medium, color = p.text, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        if (!item.description.isNullOrEmpty() && item.description != item.value) { Text(item.description, color = p.mute, fontSize = PebbleFont.caption, maxLines = 1, overflow = TextOverflow.Ellipsis) }
                                    }
                                    TagPill(text = store.t("mentionActionFile"), bg = p.s1, fg = p.text2)
                                }
                            }
                        }
                    }
                }
            }
        }
        Column(modifier = Modifier.fillMaxWidth().onSizeChanged { onHeightPxChanged?.invoke(it.height) } .then(Modifier.bottomFadeScrim(p.page, fadeHeight = 32.dp)), horizontalAlignment = Alignment.CenterHorizontally) {
            Column(modifier = Modifier .padding(start = hPad, end = hPad, top = if (inDesktopSidebar) 10.dp else 24.dp, bottom = if (inDesktopSidebar) 10.dp else 8.dp) .widthIn(max = ChatThreadMaxWidth) .fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                topDock?.invoke(); val effectiveResume: (suspend () -> Unit) = onResumeQueue ?: { store.resumeBotQueue(botId) }
                AnimatedVisibility(visible = pendingAttachments.isNotEmpty(), enter = fadeIn() + expandVertically(expandFrom = Alignment.Bottom), exit = fadeOut() + shrinkVertically(shrinkTowards = Alignment.Bottom)) {
                    Row(modifier = Modifier .fillMaxWidth() .horizontalScroll(rememberScrollState()) .padding(end = 10.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                        pendingAttachments.forEach { att -> val imgIdx = if (att.isImage) (imageIndexById[att.id] ?: 0) else 0
                            Box(modifier = Modifier.padding(top = 10.dp, end = 10.dp)) {
                                val borderColor = if (att.error != null) p.danger else p.s2
                                if (att.isImage) {
                                    val thumbBitmap by produceState<Bitmap?>(initialValue = null, key1 = att.id, key2 = att.previewBytes != null) { val bytes = att.previewBytes ?: return@produceState; value = withContext(Dispatchers.IO) { runCatching { val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }; BitmapFactory.decodeByteArray(bytes, 0, bytes.size, bounds); val maxSide = maxOf(bounds.outWidth, bounds.outHeight).coerceAtLeast(1); var sample = 1; while (maxSide / (sample * 2) >= 192) sample *= 2; val opts = BitmapFactory.Options().apply { inSampleSize = sample }; BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts) }.getOrNull() } }
                                    val thumb = remember(thumbBitmap) { thumbBitmap?.asImageBitmap() }
                                    val canPreviewImage = onPreviewAttachment != null && (att.previewBytes != null || att.uploadBytes != null || att.media != null)
                                    val canTransferImage = hasTransferableImageContent(att)
                                    val hasImageActions = canTransferImage && (onCopyImageAttachment != null || onCutImageAttachment != null)
                                    val isSelectedImage = selectedImageAttachmentId == att.id || menuImageAttachmentId == att.id
                                    val effectiveBorderColor = when {
                                        att.error != null -> p.danger
                                        isSelectedImage -> pal.accent
                                        else -> borderColor
                                    }
                                    val effectiveBorderWidth = if (isSelectedImage && att.error == null) 2.dp else 1.dp
                                    val canDragImage = canTransferImage && draftKey.isNotEmpty()
                                    val thumbHaptic = LocalHapticFeedback.current
                                    Box {
                                        Box(
                                            modifier = Modifier
                                                .size(56.dp)
                                                .testTag("chat.composer.image.${att.id}")
                                                .clip(RoundedCornerShape(10.dp))
                                                .background(p.s1)
                                                .border(effectiveBorderWidth, effectiveBorderColor, RoundedCornerShape(10.dp))
                                                .then(
                                                    if (hasImageActions || canDragImage) {
                                                        Modifier.pointerInput(att.id, hasImageActions, canDragImage, compact, draftKey, uploadBotId, thumbBitmap) {
                                                            val touchSlop = viewConfig.touchSlop
                                                            awaitPointerEventScope {
                                                                while (true) {
                                                                    val downEvent = awaitPointerEvent(PointerEventPass.Initial)
                                                                    val downChange = downEvent.changes.firstOrNull { it.pressed } ?: continue
                                                                    if (downEvent.type == PointerEventType.Press && downEvent.buttons.isSecondaryPressed && hasImageActions) {
                                                                        selectedImageAttachmentId = att.id
                                                                        menuImageAttachmentId = att.id
                                                                        downEvent.changes.forEach { it.consume() }
                                                                        continue
                                                                    }
                                                                    if (!canDragImage) continue
                                                                    val pointerType = downChange.type
                                                                    val isPointerDragCandidate =
                                                                        (pointerType == PointerType.Mouse || pointerType == PointerType.Stylus) &&
                                                                            downEvent.buttons.isPrimaryPressed
                                                                    val isTabletVerticalTouchDrag = !compact && pointerType == PointerType.Touch
                                                                    if (!isPointerDragCandidate && !isTabletVerticalTouchDrag) continue
                                                                    val startPos = downChange.position
                                                                    var dragStarted = false
                                                                    while (true) {
                                                                        val moveEvent = awaitPointerEvent(PointerEventPass.Initial)
                                                                        val cur = moveEvent.changes.firstOrNull { it.id == downChange.id } ?: break
                                                                        if (!cur.pressed) break
                                                                        val dx = cur.position.x - startPos.x
                                                                        val dy = cur.position.y - startPos.y
                                                                        val shouldStart = if (isPointerDragCandidate) {
                                                                            hypot(dx.toDouble(), dy.toDouble()) > touchSlop
                                                                        } else {
                                                                            abs(dy) > touchSlop * 1.3f && abs(dy) > abs(dx) * 1.4f
                                                                        }
                                                                        if (shouldStart && !dragStarted) {
                                                                            dragStarted = true
                                                                            menuImageAttachmentId = null
                                                                            selectedImageAttachmentId = att.id
                                                                            startComposerImageSystemDrag(
                                                                                view = hostView,
                                                                                context = context,
                                                                                att = att,
                                                                                sourceDraftKey = draftKey,
                                                                                sourceBotId = uploadBotId,
                                                                                thumbnailBitmap = thumbBitmap,
                                                                            )
                                                                            break
                                                                        }
                                                                    }
                                                                }
                                                            }
                                                        }
                                                    } else {
                                                        Modifier
                                                    },
                                                )
                                                .then(
                                                    if (canPreviewImage || hasImageActions) {
                                                        Modifier.combinedClickable(
                                                            role = androidx.compose.ui.semantics.Role.Button,
                                                            onClickLabel = store.t("imgPreviewTitle"),
                                                            onClick = {
                                                                selectedImageAttachmentId = att.id
                                                                if (canPreviewImage) {
                                                                    onPreviewAttachment(att)
                                                                }
                                                            },
                                                            onLongClick = if (hasImageActions) {
                                                                {
                                                                    selectedImageAttachmentId = att.id
                                                                    thumbHaptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                                    menuImageAttachmentId = att.id
                                                                }
                                                            } else null,
                                                        )
                                                    } else {
                                                        Modifier
                                                    },
                                                ),
                                        ) {
                                            if (thumb != null) { Image(bitmap = thumb, contentDescription = att.name, contentScale = ContentScale.Crop, modifier = Modifier.size(56.dp)) }
                                            if (att.uploading) {
                                                Box(modifier = Modifier .align(Alignment.Center) .clip(RoundedCornerShape(6.dp)) .background(Color.Black.copy(alpha = 0.64f)) .padding(horizontal = 4.dp, vertical = 2.dp)) {
                                                    val pct = att.progress
                                                    if (pct != null && pct in 1..99) {
                                                        Text(text = "$pct%", color = Color.White, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold)
                                                    } else {
                                                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 1.5.dp, color = Color.White)
                                                    }
                                                }
                                            } else if (att.error != null && att.uploadBytes != null && onRetryAttachment != null) {
                                                Box(
                                                    modifier = Modifier.align(Alignment.Center).size(48.dp)
                                                        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, role = androidx.compose.ui.semantics.Role.Button, onClickLabel = store.t("retryUpload")) {
                                                            onRetryAttachment(att.id)
                                                        },
                                                    contentAlignment = Alignment.Center,
                                                ) {
                                                    Box(modifier = Modifier .size(24.dp) .clip(CircleShape) .background(p.card), contentAlignment = Alignment.Center) {
                                                        Icon(
                                                            painterResource(PebbleIcons.Refresh),
                                                            contentDescription = store.t("retryUpload"),
                                                            tint = p.danger,
                                                            modifier = Modifier.size(14.dp),
                                                        )
                                                    }
                                                }
                                            }
                                            if (imgIdx > 0) { Box(modifier = Modifier .align(Alignment.BottomStart) .padding(3.dp) .clip(RoundedCornerShape(5.dp)) .background(Color.Black.copy(alpha = 0.64f)) .padding(horizontal = 4.dp, vertical = 1.dp)) { Text(text = "#$imgIdx", color = Color.White, fontSize = PebbleFont.caption, fontWeight = FontWeight.SemiBold) } }
                                        }
                                        if (menuImageAttachmentId == att.id && hasImageActions) {
                                            DropdownMenu(
                                                expanded = true,
                                                onDismissRequest = { menuImageAttachmentId = null },
                                                containerColor = p.card,
                                                modifier = Modifier.testTag("chat.composer.attMenu"),
                                            ) {
                                                if (onCopyImageAttachment != null) {
                                                    DropdownMenuItem(
                                                        text = { Text(store.t("imgPreviewCopy"), color = p.text, fontSize = PebbleFont.body) },
                                                        leadingIcon = { Icon(painterResource(PebbleIcons.ContentPaste), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                                                        enabled = canTransferImage,
                                                        onClick = {
                                                            menuImageAttachmentId = null
                                                            onCopyImageAttachment(att)
                                                        },
                                                        modifier = Modifier.testTag("chat.composer.attMenu.copy"),
                                                    )
                                                }
                                                if (onCutImageAttachment != null) {
                                                    DropdownMenuItem(
                                                        text = { Text(store.t("composerCutImage"), color = p.text, fontSize = PebbleFont.body) },
                                                        leadingIcon = { Icon(painterResource(PebbleIcons.ContentCut), contentDescription = null, tint = p.text2, modifier = Modifier.size(18.dp)) },
                                                        enabled = canTransferImage,
                                                        onClick = {
                                                            menuImageAttachmentId = null
                                                            onCutImageAttachment(att)
                                                        },
                                                        modifier = Modifier.testTag("chat.composer.attMenu.cut"),
                                                    )
                                                }
                                            }
                                        }
                                    }
                                } else {
                                    val isTextPreviewable = att.pastedText != null || isPreviewableTextAttachment(att.name, att.mimeType, isImage = false)
                                    val canPreview = isTextPreviewable && onPreviewAttachment != null
                                    val metaSub = remember(att.name, att.mimeType, att.charCount, att.pastedText, att.uploadBytes, isTextPreviewable) {
                                        if (!isTextPreviewable) {
                                            ""
                                        } else {
                                            val badge = attachmentFormatBadge(att.name, att.mimeType)
                                            val chars = att.charCount ?: att.pastedText?.length
                                            when {
                                                chars != null -> "$badge · ${formatCompactCharCount(chars)}"
                                                att.uploadBytes != null -> "$badge · ${ai.pebble.android.data.formatByteSize(att.uploadBytes.size.toLong(), includeGb = false)}"
                                                else -> badge
                                            }
                                        }
                                    }
                                    val chipClickMod = if (canPreview) {
                                        Modifier
                                            .testTag("chat.composer.attachment.${att.id}")
                                            .clickable(
                                                role = androidx.compose.ui.semantics.Role.Button,
                                                onClickLabel = store.t("attachmentPreview"),
                                            ) { onPreviewAttachment?.invoke(att) }
                                    } else {
                                        Modifier.testTag("chat.composer.attachment.${att.id}")
                                    }
                                    Row(
                                        modifier = Modifier
                                            .widthIn(min = if (canPreview) 144.dp else 0.dp, max = 236.dp)
                                            .heightIn(min = 48.dp)
                                            .clip(RoundedCornerShape(12.dp))
                                            .background(p.card)
                                            .border(1.dp, borderColor, RoundedCornerShape(12.dp))
                                            .then(chipClickMod)
                                            .padding(start = 10.dp, end = 24.dp, top = 6.dp, bottom = 6.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    ) {
                                        Icon(
                                            painterResource(PebbleIcons.Description),
                                            contentDescription = null,
                                            tint = p.text2,
                                            modifier = Modifier.size(16.dp),
                                        )
                                        Column(
                                            modifier = Modifier.weight(1f, fill = false),
                                            verticalArrangement = Arrangement.spacedBy(1.dp),
                                        ) {
                                            Text(
                                                att.name,
                                                color = p.text,
                                                fontSize = PebbleFont.secondary,
                                                fontWeight = FontWeight.Medium,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (metaSub.isNotEmpty()) {
                                                Text(
                                                    metaSub,
                                                    color = p.mute,
                                                    fontSize = PebbleFont.caption,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                        if (att.uploading) {
                                            val pct = att.progress
                                            if (pct != null && pct in 1..99) {
                                                Text(text = "$pct%", color = p.text2, fontSize = PebbleFont.caption)
                                            } else {
                                                CircularProgressIndicator(modifier = Modifier.size(12.dp), strokeWidth = 1.5.dp, color = p.accent)
                                            }
                                        } else if (att.error != null && att.uploadBytes != null && onRetryAttachment != null) {
                                            Box(
                                                modifier = Modifier
                                                    .size(48.dp)
                                                    .clickable(
                                                        interactionSource = remember { MutableInteractionSource() },
                                                        indication = null,
                                                        role = androidx.compose.ui.semantics.Role.Button,
                                                        onClickLabel = store.t("retryUpload"),
                                                    ) { onRetryAttachment(att.id) },
                                                contentAlignment = Alignment.Center,
                                            ) {
                                                Icon(
                                                    painterResource(PebbleIcons.Refresh),
                                                    contentDescription = store.t("retryUpload"),
                                                    tint = p.danger,
                                                    modifier = Modifier.size(16.dp),
                                                )
                                            }
                                        }
                                    }
                                }
                                Box(
                                    modifier = Modifier.align(Alignment.TopEnd).offset(x = 24.dp, y = (-24).dp).size(48.dp)
                                        .clickable(interactionSource = remember { MutableInteractionSource() }, indication = null, role = androidx.compose.ui.semantics.Role.Button, onClickLabel = store.t("attachmentRemove")) {
                                            onRemoveAttachment(att.id)
                                        },
                                    contentAlignment = Alignment.Center,
                                ) { Box(modifier = Modifier .size(20.dp) .clip(CircleShape) .background(p.text), contentAlignment = Alignment.Center) { Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("attachmentRemove"), tint = p.card, modifier = Modifier.size(12.dp)) } }
                            }
                        }
                    }
                }
            val defaultRunningMode = if (store.settings?.defaultRunningSendMode == "queue") "queue" else "steer"; val runningWithContent = running && hasContent && !isImmediateSlashDraft; val effectiveRunningMode = if (isSlashDraft) "queue" else defaultRunningMode; val canFlipMode = runningWithContent && !isSlashDraft; val showResume = !running && queueHeld && !hasContent && (queuedItems.isNotEmpty() || queuedCount > 0); val floatBg = if (p.dark) p.card else Color.White; val cardTapInteraction = remember { MutableInteractionSource() }
            val latestVisibleMessage = if (allowComposerPrediction) {
                ai.pebble.android.data.resolveLatestVisibleMessageForPrediction(store.msgs[botId], bot?.lastMessage)
            } else null
            val hasPendingInteraction = if (allowComposerPrediction) {
                ai.pebble.android.data.hasPendingComposerPredictionInteraction(
                    botId = botId,
                    sessionId = ai.pebble.android.data.resolveComposerPredictionSessionId(bot, latestVisibleMessage),
                    messages = store.msgs[botId],
                    latestVisibleMessage = latestVisibleMessage,
                    approvals = store.approvals,
                    questions = store.questions,
                    secrets = store.secrets,
                    takeovers = store.takeovers,
                )
            } else false
            val predictionTriggerOwner = remember { Any() }
            val isComposerLayerActive = ai.pebble.android.ui.theme.LocalIsLifecycleStarted.current
            val isComposing by remember(textFieldState) { derivedStateOf { textFieldState.composition != null } }
            val isDraftEmpty by remember(textFieldState) { derivedStateOf { textFieldState.text.isEmpty() && textFieldState.composition == null } }
            if (allowComposerPrediction) {
                val isChatVisibleForPrediction = isComposerLayerActive && store.inForeground && store.activeChat == botId
                val isVoiceActive = voiceState !is VoiceInputUiState.Idle
                val isTurnRunning = running || showStop
                val hasPendingForward = pendingForward != null
                val attachmentCount = pendingAttachments.size
                LaunchedEffect(
                    botId,
                    store.isConnected,
                    isChatVisibleForPrediction,
                    store.settings != null,
                    store.settings?.composerPredictionsEnabled,
                    bot?.id,
                    bot?.isBusy,
                    bot?.compacting,
                    bot?.queued,
                    bot?.session?.id,
                    bot?.session?.sessionId,
                    bot?.composerPrediction,
                    isDraftEmpty,
                    attachmentCount,
                    hasPendingForward,
                    hasPendingInteraction,
                    isTurnRunning,
                    queuedCount,
                    isVoiceActive,
                    latestVisibleMessage?.id,
                    latestVisibleMessage?.role,
                    latestVisibleMessage?.sessionId,
                    latestVisibleMessage?.body?.isNotBlank(),
                ) {
                    store.evaluateComposerPredictionTrigger(
                        owner = predictionTriggerOwner,
                        botId = botId,
                        isChatVisible = isChatVisibleForPrediction,
                        bot = bot,
                        draftEmpty = isDraftEmpty,
                        attachmentCount = attachmentCount,
                        pendingForward = hasPendingForward,
                        running = isTurnRunning,
                        queuedCount = queuedCount,
                        voiceActive = isVoiceActive,
                        latestVisibleMessage = latestVisibleMessage,
                    )
                }
                DisposableEffect(botId) {
                    onDispose {
                        store.onComposerPredictionChatDisposed(predictionTriggerOwner, botId)
                    }
                }
            }
            val prefs = remember(context) { context.getSharedPreferences("pebble_prefs", android.content.Context.MODE_PRIVATE) }
            var bgModelHintDismissed by remember(prefs) { mutableStateOf(prefs.getBoolean("composer_pred_bg_hint_dismissed", false)) }
            val ghostPrediction = if (allowComposerPrediction && pendingForward == null) {
                ai.pebble.android.data.resolveActiveComposerPrediction(
                    enabled = store.settings?.composerPredictionsEnabled != false,
                    bot = bot,
                    draft = if (isDraftEmpty) "" else "x",
                    isComposing = isComposing,
                    attachmentCount = pendingAttachments.size,
                    running = running || showStop,
                    queuedCount = queuedCount,
                    voiceActive = voiceState !is VoiceInputUiState.Idle,
                    latestVisibleMessage = latestVisibleMessage,
                    hasPendingInteraction = hasPendingInteraction,
                )
            } else ""
            val showBgModelHint = ai.pebble.android.data.shouldShowComposerPredictionBgModelHint(
                allowComposerPrediction = allowComposerPrediction,
                settings = store.settings,
                bot = bot,
                draft = if (isDraftEmpty) "" else "x",
                isComposing = isComposing,
                attachmentCount = pendingAttachments.size,
                running = running || showStop,
                queuedCount = queuedCount,
                voiceActive = voiceState !is VoiceInputUiState.Idle,
                pendingForward = pendingForward != null,
                latestVisibleMessage = latestVisibleMessage,
                dismissed = bgModelHintDismissed,
            )
            val acceptGhostPrediction: () -> Unit = {
                if (ghostPrediction.isNotEmpty()) {
                    onDismissAutocomplete()
                    onUpdateInput(ghostPrediction)
                    focusComposer()
                }
            }
            val dismissGhostPrediction: () -> Unit = {
                if (ghostPrediction.isNotEmpty()) {
                    store.dismissComposerPrediction(botId)
                }
            }
            VoiceRecordingHud(
                store = store,
                state = voiceState,
                audioLevelFlow = voiceController.audioLevel,
                isPolishingInBackground = isVoicePolishingInBackground,
                onCancel = { voiceController.cancel() },
                onStopAndCommit = { voiceController.stopAndCommit() },
                onDismissError = { voiceController.dismissError() },
                onOpenSettings = openAppSettings,
                onRetryPending = { voiceController.retryPendingRecording() },
                onSwitchEnginePending = { voiceController.switchEngineAndRetryPending() },
                onDiscardPending = { voiceController.discardPendingRecording() },
            )
            if (showBgModelHint) {
                Surface(
                    color = p.s1,
                    shape = RoundedCornerShape(12.dp),
                    border = BorderStroke(1.dp, p.s2),
                    modifier = Modifier.fillMaxWidth().padding(bottom = 6.dp).testTag("chat_composer_bg_model_hint"),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = store.t("composerPredictionComposerHint"),
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        if (onOpenModelsSettings != null) {
                            OutlinedButton(
                                onClick = onOpenModelsSettings,
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                modifier = Modifier.testTag("chat_composer_bg_model_hint_open"),
                            ) {
                                Text(store.t("bgModelOpenModelsSettings"), fontSize = PebbleFont.caption)
                            }
                        }
                        IconButton(
                            onClick = {
                                bgModelHintDismissed = true
                                prefs.edit().putBoolean("composer_pred_bg_hint_dismissed", true).apply()
                            },
                            modifier = Modifier.testTag("chat_composer_bg_model_hint_dismiss"),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Close),
                                contentDescription = store.t("composerPredictionHintDismiss"),
                                tint = p.mute,
                                modifier = Modifier.size(16.dp),
                            )
                        }
                    }
                }
            }
            Surface(color = floatBg, shape = PebbleDimens.composerShape, shadowElevation = 3.dp, modifier = Modifier.fillMaxWidth()) {
                Column(
                    modifier = Modifier.fillMaxWidth()
                        .clickable(interactionSource = cardTapInteraction, indication = null, onClick = focusComposer),
                ) {
                    if (pendingForward != null && onCancelForward != null) { ComposerForwardPreviewBar(store = store, forward = pendingForward, accentColor = pal.collabInk, onCancel = onCancelForward) }
                    else if (replyTo != null && onCancelReply != null) { ComposerReplyPreviewBar(store = store, reply = replyTo, botName = botName, accentColor = pal.collabInk, onCancel = onCancelReply) }
                    val composerTextStyle = LocalTextStyle.current.merge(
                        TextStyle(
                            color = p.text,
                            fontSize = PebbleFont.body,
                            lineHeight = PebbleFont.body * COMPOSER_TEXT_LINE_HEIGHT_MULTIPLIER,
                        ),
                    )
                    Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.Top) {
                    Box(modifier = Modifier.weight(1f)) {
                    BasicTextField(
                        state = textFieldState,
                        textStyle = composerTextStyle,
                        cursorBrush = SolidColor(pal.accent),
                        inputTransformation = longPasteTransformation,
                        lineLimits = TextFieldLineLimits.MultiLine(minHeightInLines = 1, maxHeightInLines = COMPOSER_INPUT_MAX_LINES),
                        decorator = { innerTextField ->
                            Box(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = COMPOSER_INPUT_MIN_HEIGHT_DP.dp)
                                    .padding(
                                        start = COMPOSER_INPUT_START_PAD_DP.dp,
                                        end = if (ghostPrediction.isNotEmpty()) COMPOSER_INPUT_GHOST_END_PAD_DP.dp else COMPOSER_INPUT_END_PAD_DP.dp,
                                        top = COMPOSER_INPUT_TOP_PAD_DP.dp,
                                        bottom = COMPOSER_INPUT_BOTTOM_PAD_DP.dp,
                                    ),
                                contentAlignment = Alignment.TopStart,
                            ) {
                                if (isDraftEmpty) {
                                    Text(
                                        text = ghostPrediction.ifEmpty {
                                            if (pendingForward != null) store.t("msgForwardCommentPh")
                                            else placeholderOverride ?: store.t("msgBotPh", mapOf("name" to botName))
                                        },
                                        style = composerTextStyle.copy(color = p.mute),
                                        maxLines = if (ghostPrediction.isNotEmpty()) COMPOSER_GHOST_MAX_LINES else 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                innerTextField()
                            }
                        },
                        modifier = Modifier.fillMaxWidth().focusRequester(inputFocus).onFocusChanged { isInputFocused = it.isFocused; if (it.isFocused) selectedImageAttachmentId = null }.contentReceiver(receiveContentListener).onPreviewKeyEvent { ev ->
                                val imeComposing = textFieldState.composition != null
                                if (imeComposing) return@onPreviewKeyEvent false
                                if (ev.type == KeyEventType.KeyDown && ev.key == Key.Tab && ai.pebble.android.data.shouldAcceptComposerPredictionOnTab(isComposing = false, shiftPressed = ev.isShiftPressed, ctrlPressed = ev.isCtrlPressed, metaPressed = ev.isMetaPressed, autocompleteOpen = showSlashAC || showMentionAC, draftEmpty = textFieldState.text.isEmpty(), ghostPrediction = ghostPrediction)) {
                                    acceptGhostPrediction()
                                    return@onPreviewKeyEvent true
                                }
                                if (ev.type == KeyEventType.KeyDown && ev.key == Key.Escape && ai.pebble.android.data.shouldDismissComposerPredictionOnEscape(isComposing = false, autocompleteOpen = showSlashAC || showMentionAC, hasPendingForwardOrReply = pendingForward != null || replyTo != null, draftEmpty = textFieldState.text.isEmpty(), ghostPrediction = ghostPrediction)) {
                                    dismissGhostPrediction()
                                    return@onPreviewKeyEvent true
                                }
                                if (ev.type == KeyEventType.KeyDown && (ev.key == Key.Enter || ev.key == Key.NumPadEnter) && ai.pebble.android.data.shouldHandleComposerEnterKey(isComposing = false, shiftPressed = ev.isShiftPressed, autocompleteOpen = showSlashAC || showMentionAC)) {
                                    val altMod = ev.isCtrlPressed || ev.isMetaPressed
                                    when {
                                        showStop -> { if (!stopGuardActive) onInterrupt(); true }
                                        showResume -> {
                                            scope.launch {
                                                runCatching { effectiveResume() }
                                                    .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                            }
                                            true
                                        }
                                        hasContent && !hasUploading && !sending -> {
                                            if (runningWithContent) {
                                                val mode = when {
                                                    isSlashDraft -> "queue"
                                                    altMod -> if (defaultRunningMode == "steer") "queue" else "steer"
                                                    else -> defaultRunningMode
                                                }
                                                onSubmit(mode)
                                            } else { onSubmit(null) }
                                            true
                                        } else -> false
                                    }
                                } else { false }
                            }
                            .testTag("voice_composer_input"),
                    )
                    if (!isInputFocused && voiceSettings.unfocusedLongPressEnabled) {
                        Box(
                            modifier = Modifier
                                .matchParentSize()
                                .pointerInput(voiceSettings.unfocusedLongPressEnabled, cancelDragThresholdPx) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            val down = awaitPointerEvent(PointerEventPass.Initial)
                                            if (!down.changes.any { it.pressed }) continue
                                            val longPressReleasedEarly = withTimeoutOrNull(180L) {
                                                while (true) {
                                                    val ev = awaitPointerEvent(PointerEventPass.Initial)
                                                    if (ev.changes.all { !it.pressed }) break
                                                }
                                                true
                                            }
                                            if (longPressReleasedEarly != null) {
                                                // Short tap: focus input box and open IME normally
                                                focusComposer()
                                            } else {
                                                // Long press (>=180ms): start voice input immediately in HOLD_TO_TALK mode
                                                voiceHaptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                voiceController.start(mode = VoiceRecordingMode.HOLD_TO_TALK)
                                                var totalDragY = 0f
                                                var shouldCancel = false
                                                while (true) {
                                                    val ev = awaitPointerEvent(PointerEventPass.Initial)
                                                    val anyPressed = ev.changes.any { it.pressed }
                                                    val dragY = ev.changes.firstOrNull()?.positionChange()?.y ?: 0f
                                                    totalDragY += dragY
                                                    val nextCancel = totalDragY < -cancelDragThresholdPx
                                                    if (nextCancel != shouldCancel) {
                                                        shouldCancel = nextCancel
                                                        voiceController.setWillCancel(shouldCancel)
                                                    }
                                                    if (!anyPressed) break
                                                }
                                                if (shouldCancel) {
                                                    voiceController.cancel()
                                                } else {
                                                    voiceController.stopAndCommit()
                                                }
                                            }
                                        }
                                    }
                                }
                                .testTag("voice_composer_unfocused_overlay"),
                        )
                    }
                    }
                    if (ghostPrediction.isNotEmpty()) {
                        Row(
                            modifier = Modifier.padding(end = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            IconButton(
                                onClick = acceptGhostPrediction,
                                modifier = Modifier.testTag("chat_composer_ghost_accept"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.ArrowForward),
                                    contentDescription = store.t("composerPredictionAccept"),
                                    tint = p.text2,
                                    modifier = Modifier.size(18.dp),
                                )
                            }
                            IconButton(
                                onClick = dismissGhostPrediction,
                                modifier = Modifier.testTag("chat_composer_ghost_dismiss"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("composerPredictionDismiss"),
                                    tint = p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    }
                    }
                    Row(modifier = Modifier .fillMaxWidth() .padding(start = 8.dp, end = 8.dp, bottom = 6.dp), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                        val haptic = LocalHapticFeedback.current
                        Box {
                            IconButton(
                                onClick = {
                                    keyboardController?.hide()
                                    canPasteClipboard = onPasteUris != null && hasClipboardAttachment(context)
                                    attachMenuOpen = true
                                },
                                modifier = Modifier.testTag("chat.composer.attach"),
                            ) { Icon(painter = painterResource(PebbleIcons.Add), contentDescription = store.t("composerMoreActions"), tint = p.text2, modifier = Modifier.size(scaledIconDp(20.dp))) }
                        }
                        Row(modifier = Modifier.weight(1f), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(2.dp, Alignment.End)) {
                            if (showContextRing && store.resolvedUIMode.chatFlag("contextCache")) { ComposerContextRing(store = store, botId = botId, bot = bot, contextBotId = contextBotId, running = running, onCompactNow = onCompactNow, allowRotate = allowRotate, onError = onError) }
                            val activeThinkingLabel = remember(compactDisplay.thinkingLevel, bot?.modelOptions, effectiveHarness, store.settings?.harnesses, store.langRevision) {
                                resolveComposerThinkingLabel(
                                    compactDisplay.thinkingLevel,
                                    bot?.modelOptions,
                                    store::t,
                                    store.harnessInfo(effectiveHarness)?.modelOptions,
                                )
                            }
                            val fullModelLabel = compactDisplay.label
                            val shortModelLabel = remember(fullModelLabel, effectiveHarness) { formatCompactModelLabelWithLogo(fullModelLabel, harnessId = effectiveHarness) }
                            val hasShortModelLabel = shortModelLabel != fullModelLabel
                            val preferShortModelLabel = hasShortModelLabel && (compact || inDesktopSidebar)
                            val primaryModelLabel = if (preferShortModelLabel) shortModelLabel else fullModelLabel
                            val compactNoThinkingLabel = if (hasShortModelLabel) shortModelLabel else fullModelLabel
                            val fullModelDesc = if (activeThinkingLabel != null) "$fullModelLabel · $activeThinkingLabel" else fullModelLabel
                            val defaultPermMode = store.resolveGlobalPermissionMode(effectiveHarness)
                            val showNonDefaultPerm = activePermMode == "plan" || (activePermMode == "ask" && defaultPermMode != "ask")
                            TextButton(onClick = { chatSettingsOpen = true }, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 4.dp), colors = ButtonDefaults.textButtonColors(contentColor = p.text), modifier = Modifier .weight(1f, fill = false) .heightIn(min = 40.dp) .semantics { contentDescription = store.t("chatSettings"); stateDescription = fullModelDesc } .testTag("chat.composer.modelTrigger")) {
                                SubcomposeLayout { constraints ->
                                    val maxW = constraints.maxWidth
                                    val unbounded = constraints.copy(minWidth = 0, maxWidth = Constraints.Infinity)
                                    val fullPlaceable = subcompose("full") {
                                        Row(verticalAlignment = Alignment.CenterVertically) {
                                            if (effectiveHarness.isNotEmpty()) { HarnessIcon(id = effectiveHarness, size = 16.dp, modifier = Modifier.padding(end = 6.dp)) }
                                            Text(text = primaryModelLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false)
                                            if (activeThinkingLabel != null) { Text(text = activeThinkingLabel, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, modifier = Modifier.padding(start = 6.dp)) }
                                            if (showNonDefaultPerm) { Surface(color = if (activePermMode == "plan") p.lilac else p.s1, shape = CircleShape, modifier = Modifier.padding(start = 6.dp)) { Text(text = store.t("permMode_$activePermMode"), color = if (activePermMode == "plan") p.lilacInk else p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp)) } }
                                            Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier .padding(start = 2.dp) .size(scaledIconDp(16.dp)))
                                        }
                                    }.first().measure(unbounded)
                                    val chosen = if (fullPlaceable.width <= maxW) {
                                        fullPlaceable
                                    } else {
                                        val shortWithThinking = if (!preferShortModelLabel && hasShortModelLabel) {
                                            subcompose("short_full") {
                                                Row(verticalAlignment = Alignment.CenterVertically) {
                                                    if (effectiveHarness.isNotEmpty()) { HarnessIcon(id = effectiveHarness, size = 16.dp, modifier = Modifier.padding(end = 6.dp)) }
                                                    Text(text = shortModelLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false)
                                                    if (activeThinkingLabel != null) { Text(text = activeThinkingLabel, color = p.mute, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, modifier = Modifier.padding(start = 6.dp)) }
                                                    if (showNonDefaultPerm) { Surface(color = if (activePermMode == "plan") p.lilac else p.s1, shape = CircleShape, modifier = Modifier.padding(start = 6.dp)) { Text(text = store.t("permMode_$activePermMode"), color = if (activePermMode == "plan") p.lilacInk else p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp)) } }
                                                    Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier .padding(start = 2.dp) .size(scaledIconDp(16.dp)))
                                                }
                                            }.first().measure(unbounded)
                                        } else {
                                            null
                                        }
                                        when {
                                            shortWithThinking != null && shortWithThinking.width <= maxW -> shortWithThinking
                                            activeThinkingLabel != null -> {
                                                val compactPlaceable = subcompose("compact") {
                                                    Row(verticalAlignment = Alignment.CenterVertically) {
                                                        if (effectiveHarness.isNotEmpty()) { HarnessIcon(id = effectiveHarness, size = 16.dp, modifier = Modifier.padding(end = 6.dp)) }
                                                        Text(text = compactNoThinkingLabel, color = p.text, fontSize = PebbleFont.secondary, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false)
                                                        if (showNonDefaultPerm) { Surface(color = if (activePermMode == "plan") p.lilac else p.s1, shape = CircleShape, modifier = Modifier.padding(start = 6.dp)) { Text(text = store.t("permMode_$activePermMode"), color = if (activePermMode == "plan") p.lilacInk else p.text2, fontSize = PebbleFont.caption, fontWeight = FontWeight.Medium, maxLines = 1, softWrap = false, modifier = Modifier.padding(horizontal = 6.dp, vertical = 1.dp)) } }
                                                        Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier .padding(start = 2.dp) .size(scaledIconDp(16.dp)))
                                                    }
                                                }.first().measure(unbounded)
                                                if (compactPlaceable.width <= maxW) compactPlaceable
                                                else subcompose("icon") {
                                                    if (effectiveHarness.isNotEmpty()) { HarnessIcon(id = effectiveHarness, size = 16.dp) }
                                                    else { Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(16.dp))) }
                                                }.first().measure(constraints.copy(minWidth = 0))
                                            }
                                            else -> subcompose("icon") {
                                                if (effectiveHarness.isNotEmpty()) { HarnessIcon(id = effectiveHarness, size = 16.dp) }
                                                else { Icon(painter = painterResource(PebbleIcons.ExpandMore), contentDescription = null, tint = p.mute, modifier = Modifier.size(scaledIconDp(16.dp))) }
                                            }.first().measure(constraints.copy(minWidth = 0))
                                        }
                                    }
                                    layout(chosen.width.coerceAtMost(maxW), chosen.height) { chosen.placeRelative(0, 0) }
                                }
                            }
                        }
                        val sendEnabled = if (showStop) !stopGuardActive else (showResume || (hasContent && !hasUploading && !sending))
                        val btnBg = when {
                            showStop -> p.danger; runningWithContent && effectiveRunningMode == "queue" -> p.s2
                            sendEnabled -> pal.accent
                            else -> p.s2
                        }
                        val btnFg = when {
                            showStop -> Color.White; runningWithContent && effectiveRunningMode == "queue" -> p.text
                            sendEnabled -> pal.onAccent
                            else -> p.mute
                        }
                        val sendIcon = when {
                            showStop -> PebbleIcons.Stop; showResume -> PebbleIcons.PlayArrow
                            runningWithContent && effectiveRunningMode == "queue" -> PebbleIcons.Schedule
                            else -> PebbleIcons.ArrowUpward
                        }
                        val sendDesc = when {
                            showStop -> store.t("stopOutput"); showResume -> store.t("sendResume"); runningWithContent && effectiveRunningMode == "queue" -> store.t("sendQueue")
                            runningWithContent -> store.t(if (supportsSteer) "sendSteer" else "sendSteerQueuedFront")
                            else -> store.t("sendMsg")
                        }
                        val isVoiceListening = voiceState is VoiceInputUiState.Listening
                        val micGestureMachine = remember(botId, cancelDragThresholdPx, tapSlopPx) {
                            VoiceHoldGestureStateMachine(
                                cancelThresholdPx = cancelDragThresholdPx,
                                tapSlopPx = tapSlopPx,
                            )
                        }
                        IconButton(
                            onClick = {
                                // Accessibility / keyboard fallback when pointerInput did not consume touch events.
                                if (voiceController.isBusy) {
                                    voiceController.stopAndCommit()
                                } else {
                                    voiceController.start(mode = VoiceRecordingMode.LOCKED_TAP)
                                }
                            },
                            modifier = Modifier
                                .testTag("voice_composer_mic_button")
                                .pointerInput(botId, cancelDragThresholdPx, tapSlopPx) {
                                    awaitPointerEventScope {
                                        while (true) {
                                            val down = awaitPointerEvent(PointerEventPass.Initial)
                                            val downChange = down.changes.firstOrNull { it.pressed } ?: continue
                                            down.changes.forEach { it.consume() }
                                            val downUptimeMs = downChange.uptimeMillis
                                            var activePressId = 0L
                                            var holdTimerJob: kotlinx.coroutines.Job? = null

                                            fun dispatchAction(action: VoiceHoldGestureStateMachine.Action) {
                                                when (action) {
                                                    VoiceHoldGestureStateMachine.Action.None,
                                                    VoiceHoldGestureStateMachine.Action.Cancelled -> Unit
                                                    is VoiceHoldGestureStateMachine.Action.PressStarted -> {
                                                        // Start recording IMMEDIATELY at t=0ms on touch-down!
                                                        activePressId = action.pressId
                                                        voiceHaptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                                        voiceController.start(mode = VoiceRecordingMode.HOLD_TO_TALK)
                                                        holdTimerJob?.cancel()
                                                        holdTimerJob = scope.launch {
                                                            delay(VoiceHoldGestureStateMachine.DEFAULT_HOLD_DURATION_MS)
                                                            val promoted = micGestureMachine.onHoldTimerFired(
                                                                pressId = action.pressId,
                                                                canPromoteToHold = voiceController.isBusy,
                                                            )
                                                            dispatchAction(promoted)
                                                        }
                                                    }
                                                    is VoiceHoldGestureStateMachine.Action.PromotedToHold -> {
                                                        voiceHaptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                                        voiceController.setRecordingMode(VoiceRecordingMode.HOLD_TO_TALK)
                                                        voiceController.setWillCancel(action.isCancelPending)
                                                    }
                                                    is VoiceHoldGestureStateMachine.Action.CancelPendingChanged -> {
                                                        voiceController.setRecordingMode(VoiceRecordingMode.HOLD_TO_TALK)
                                                        voiceController.setWillCancel(action.isCancelPending)
                                                    }
                                                    VoiceHoldGestureStateMachine.Action.TapLocked -> {
                                                        voiceController.setRecordingMode(VoiceRecordingMode.LOCKED_TAP)
                                                    }
                                                    VoiceHoldGestureStateMachine.Action.TapStop -> {
                                                        voiceController.stopAndCommit()
                                                    }
                                                    is VoiceHoldGestureStateMachine.Action.HoldEnded -> {
                                                        if (action.shouldCancel) {
                                                            voiceController.cancel()
                                                        } else {
                                                            voiceController.stopAndCommit()
                                                        }
                                                    }
                                                }
                                            }

                                            dispatchAction(micGestureMachine.onPressDown(canStartHold = !voiceController.isBusy))

                                            try {
                                                while (true) {
                                                    val ev = awaitPointerEvent(PointerEventPass.Initial)
                                                    val primary = ev.changes.firstOrNull()
                                                    val anyPressed = ev.changes.any { it.pressed }
                                                    // Read positionChange() BEFORE consuming events; Compose returns
                                                    // Offset.Zero for consumed PointerInputChanges.
                                                    val delta = primary?.positionChange() ?: Offset.Zero
                                                    ev.changes.forEach { it.consume() }
                                                    if (primary != null) {
                                                        val elapsedMs = primary.uptimeMillis - downUptimeMs
                                                        if (activePressId != 0L &&
                                                            !micGestureMachine.isHolding &&
                                                            elapsedMs >= VoiceHoldGestureStateMachine.DEFAULT_HOLD_DURATION_MS
                                                        ) {
                                                            holdTimerJob?.cancel()
                                                            holdTimerJob = null
                                                            dispatchAction(
                                                                micGestureMachine.onHoldTimerFired(
                                                                    pressId = activePressId,
                                                                    canPromoteToHold = voiceController.isBusy,
                                                                ),
                                                            )
                                                        }
                                                        if (delta.x != 0f || delta.y != 0f) {
                                                            dispatchAction(micGestureMachine.onDragDelta(delta.x, delta.y))
                                                        }
                                                    }
                                                    if (!anyPressed) {
                                                        holdTimerJob?.cancel()
                                                        holdTimerJob = null
                                                        dispatchAction(micGestureMachine.onRelease())
                                                        break
                                                    }
                                                }
                                            } catch (ce: kotlinx.coroutines.CancellationException) {
                                                holdTimerJob?.cancel()
                                                dispatchAction(micGestureMachine.onInterrupted())
                                                throw ce
                                            }
                                        }
                                    }
                                },
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Mic),
                                contentDescription = store.t("voiceBtnAccessibility"),
                                tint = if (isVoiceListening) p.danger else p.text2,
                                modifier = Modifier.size(scaledIconDp(20.dp)),
                            )
                        }
                        Box {
                            FilledIconButton(
                                onClick = {
                                    if (sendModeMenuOpen) { sendModeMenuOpen = false; return@FilledIconButton }
                                    haptic.performHapticFeedback(if (showStop) HapticFeedbackType.LongPress else HapticFeedbackType.TextHandleMove)
                                    when {
                                        showStop -> if (!stopGuardActive) onInterrupt()
                                        showResume -> scope.launch {
                                            runCatching { (onResumeQueue ?: { store.resumeBotQueue(botId) })() }
                                                .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                        }
                                        runningWithContent -> {
                                            voicePolishAnchorHolder[0] = null
                                            voiceController.cancelBackgroundPolish()
                                            onSubmit(effectiveRunningMode)
                                        }
                                        else -> {
                                            voicePolishAnchorHolder[0] = null
                                            voiceController.cancelBackgroundPolish()
                                            onSubmit(null)
                                        }
                                    }
                                },
                                enabled = sendEnabled,
                                shape = CircleShape,
                                colors = IconButtonDefaults.filledIconButtonColors(containerColor = btnBg, contentColor = btnFg, disabledContainerColor = btnBg, disabledContentColor = btnFg),
                                modifier = Modifier.testTag("chat.composer.send")
                                    .pointerInput(canFlipMode) {
                                        if (!canFlipMode) return@pointerInput
                                        awaitPointerEventScope { while (true) { val down = awaitPointerEvent(PointerEventPass.Initial); if (down.changes.any { it.pressed }) { val longPress = withTimeoutOrNull(420L) { while (true) { val ev = awaitPointerEvent(PointerEventPass.Initial); if (ev.changes.all { !it.pressed }) break } }; if (longPress == null) { haptic.performHapticFeedback(HapticFeedbackType.LongPress); sendModeMenuOpen = true } } } }
                                    },
                            ) { Icon(painter = painterResource(sendIcon), contentDescription = sendDesc, modifier = Modifier.size(scaledIconDp(if (showStop) 16.dp else 20.dp))) }
                            if (sendModeMenuOpen && canFlipMode) {
                                DropdownMenu(expanded = true, onDismissRequest = { sendModeMenuOpen = false }, containerColor = p.card) {
                                    DropdownMenuItem(
                                        text = { Text(store.t(if (supportsSteer) "sendSteer" else "sendSteerQueuedFront"), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = { Icon(painterResource(PebbleIcons.ArrowUpward), contentDescription = null, tint = p.text2) },
                                        onClick = { sendModeMenuOpen = false; onSubmit("steer") },
                                    )
                                    DropdownMenuItem(
                                        text = { Text(store.t("sendQueue"), color = p.text, fontSize = PebbleFont.body) },
                                        leadingIcon = { Icon(painterResource(PebbleIcons.Schedule), contentDescription = null, tint = p.text2) },
                                        onClick = { sendModeMenuOpen = false; onSubmit("queue") },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    }
}
@Composable internal fun ComposerContextRing(
    store: PebbleStore,
    botId: String,
    bot: BotStatus?,
    contextBotId: String = botId,
    running: Boolean = bot?.isBusy == true,
    onCompactNow: (suspend () -> Unit)? = null,
    allowRotate: Boolean = true,
    onError: (String) -> Unit = {},
) {
    if (bot == null) return
    val p = LocalPalette.current; val scope = rememberCoroutineScope(); val fallbackWindow = store.effectiveContextWindowTokensFor(contextBotId, bot.sessionContext); val fill = remember(bot.session, bot.sessionContext, store.settings, fallbackWindow) { computeContextFillState(session = bot.session, fallbackWindowTokens = fallbackWindow) ?: ai.pebble.android.data.ContextFillState(usedTokens = 0, windowTokens = bot.session?.contextWindowTokens?.takeIf { it > 0 } ?: fallbackWindow.takeIf { it > 0 } ?: ai.pebble.android.data.DEFAULT_CONTEXT_WINDOW_TOKENS, pct = 0, fillRatio = 0f, level = ContextFillLevel.NORMAL) }; val hasCacheTouch = !bot.session?.lastCacheTouchAt.isNullOrBlank(); val thermal = if (hasCacheTouch && ai.pebble.android.data.ChatDetailVisibility.showContextCache(store.resolvedUIMode)) { rememberContextThermal(session = bot.session, fallbackTtlSec = store.effectiveFallbackTtlSecFor(contextBotId, bot.sessionContext)) } else { null }; var menuOpen by remember(botId) { mutableStateOf(false) }
    val ringColor = when (fill.level) { ContextFillLevel.HIGH -> p.danger; ContextFillLevel.WARN -> p.busy; ContextFillLevel.NORMAL -> p.text2 }
    val ratio = if (fill.usedTokens > 0) fill.fillRatio.coerceAtLeast(0.04f) else 0f; val desc = "${store.t("ctxUsageLabel")} ${formatContextFillText(fill)}"
    val isCompacting = bot.compacting == true
    val isBusy = running || bot.isBusy
    var isRotating by remember(botId) { mutableStateOf(false) }
    val compactEnabled = fill.usedTokens > 0 && !isBusy && !isCompacting && !isRotating
    val rotateEnabled = fill.usedTokens > 0 && !isBusy && !isCompacting && !isRotating
    Box {
        IconButton(onClick = { menuOpen = true }, modifier = Modifier .semantics { contentDescription = desc } .testTag("chat.composer.contextRing")) { Canvas(modifier = Modifier.size(18.dp)) { val stroke = Stroke(width = 2.dp.toPx(), cap = StrokeCap.Round); val radius = (size.minDimension - stroke.width) / 2f; val arcSize = radius * 2f; val topLeft = Offset((size.width - arcSize) / 2f, (size.height - arcSize) / 2f); val arcDimensions = Size(arcSize, arcSize); drawArc(color = p.s2, startAngle = -90f, sweepAngle = 360f, useCenter = false, topLeft = topLeft, size = arcDimensions, style = stroke); if (ratio > 0f) { drawArc(color = ringColor, startAngle = -90f, sweepAngle = 360f * ratio, useCenter = false, topLeft = topLeft, size = arcDimensions, style = stroke) } } }
        if (menuOpen) {
            DropdownMenu(expanded = true, onDismissRequest = { menuOpen = false }, containerColor = p.card) {
                Column(
                    modifier = Modifier
                        .widthIn(min = 220.dp, max = 260.dp)
                        .padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    ContextUsageDetailBlock(store = store, fill = fill, thermal = thermal)
                    HorizontalDivider(color = p.s2)
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        FilledTonalButton(
                            onClick = {
                                menuOpen = false
                                scope.launch {
                                    runCatching {
                                        if (onCompactNow != null) {
                                            onCompactNow()
                                        } else {
                                            store.sendMessage(botId, "/compact")
                                        }
                                    }
                                        .onFailure { onError(it.message ?: store.t("sendFailed")) }
                                }
                            },
                            enabled = compactEnabled,
                            colors = ButtonDefaults.filledTonalButtonColors(
                                containerColor = p.s1,
                                contentColor = p.text,
                                disabledContainerColor = p.s1.copy(alpha = 0.6f),
                                disabledContentColor = p.mute,
                            ),
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("chat.composer.contextRing.compactNow"),
                        ) {
                            Text(
                                text = store.t(if (isCompacting) "ctxCompactingStatus" else "ctxCompactNow"),
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        Text(
                            text = store.t("ctxCompactNowHint"),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                        )
                        if (allowRotate) {
                            OutlinedButton(
                                onClick = {
                                    if (isRotating) return@OutlinedButton
                                    isRotating = true
                                    scope.launch {
                                        runCatching { store.rotateBot(botId) }
                                            .onSuccess { menuOpen = false }
                                            .onFailure { onError(it.message ?: store.t("ctxRotateFailed")) }
                                        isRotating = false
                                    }
                                },
                                enabled = rotateEnabled,
                                colors = ButtonDefaults.outlinedButtonColors(
                                    contentColor = p.text2,
                                    disabledContentColor = p.mute,
                                ),
                                border = BorderStroke(1.dp, p.s2),
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .testTag("chat.composer.contextRing.rotateNow"),
                            ) {
                                Text(
                                    text = store.t(if (isRotating) "ctxRotatingStatus" else "ctxRotateNow"),
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            Text(
                                text = store.t("ctxRotateNowHint"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                }
            }
        }
    }
}
