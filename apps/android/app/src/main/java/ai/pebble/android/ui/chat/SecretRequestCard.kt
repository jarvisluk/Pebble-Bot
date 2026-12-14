package ai.pebble.android.ui.chat

import android.content.Intent
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.autofill.ContentType
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.contentType
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingSecretRequest
import ai.pebble.android.data.SecretFieldSpec
import ai.pebble.android.data.StageRef
import ai.pebble.android.data.errText
import ai.pebble.android.ui.theme.BotAvatar
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import ai.pebble.android.ui.theme.pebbleFieldColors
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

private val SecretCardShape = RoundedCornerShape(16.dp)
private val SecretFieldShape = RoundedCornerShape(12.dp)

private fun secretFieldContentType(kind: String?, allowAutofill: Boolean): ContentType? {
    if (!allowAutofill) return null
    return when (kind?.lowercase()) {
        "username" -> ContentType.Username
        "email" -> ContentType.EmailAddress
        "password" -> ContentType.Password
        "otp" -> ContentType.SmsOtpCode
        else -> null
    }
}

private fun secretFieldKeyboardOptions(kind: String?, isSecret: Boolean, allowAutofill: Boolean): KeyboardOptions {
    val kbType = when {
        kind == "otp" -> KeyboardType.Number
        kind == "email" -> KeyboardType.Email
        isSecret -> KeyboardType.Password
        else -> KeyboardType.Text
    }
    return KeyboardOptions(
        keyboardType = kbType,
        autoCorrectEnabled = allowAutofill && !isSecret && kind != "otp",
    )
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SecretRequestCardView(
    store: PebbleStore,
    request: PendingSecretRequest,
    showTaskOrigin: Boolean = false,
    inSidebar: Boolean = false,
    onOpenStageRef: (StageRef) -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val scope = rememberCoroutineScope()

    val fields = request.fields.orEmpty()
    val isMultiField = fields.isNotEmpty()
    val allowAutofill = request.preset == "website_login" || request.preset == "otp"
    val showSaveToVaultToggle = request.preset != "otp" && request.defaultSaveToVault != false

    var singleValue by remember(request.id) { mutableStateOf("") }
    val fieldValues = remember(request.id) { mutableStateMapOf<String, String>() }
    val revealed = remember(request.id) { mutableStateMapOf<String, Boolean>() }
    var saveToVault by remember(request.id) { mutableStateOf(request.defaultSaveToVault ?: true) }
    var submitting by remember(request.id) { mutableStateOf(false) }
    var copiedHost by remember(request.id) { mutableStateOf(false) }
    var localError by remember(request.id) { mutableStateOf("") }

    LaunchedEffect(request.id) {
        singleValue = ""
        fieldValues.clear()
        revealed.clear()
        saveToVault = request.defaultSaveToVault ?: true
        submitting = false
        copiedHost = false
        localError = ""
    }

    val fileLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runCatching {
            context.contentResolver.openInputStream(uri)?.bufferedReader(Charsets.UTF_8)?.use { it.readText() }
        }.getOrNull()?.let { text ->
            singleValue = text
            localError = ""
        }
    }

    val canSubmit = if (isMultiField) {
        fields.all { f -> !f.required || fieldValues[f.name].orEmpty().trim().isNotEmpty() }
    } else {
        singleValue.trim().isNotEmpty()
    }

    val nodeLabel = request.nodeName?.trim().takeIf { !it.isNullOrEmpty() }
        ?: request.nodeId?.trim().takeIf { !it.isNullOrEmpty() && it != "local" }

    val taskOriginLabel = request.taskAlias?.trim().takeIf { !it.isNullOrEmpty() }?.let {
        if (it.startsWith("@")) it else "@$it"
    } ?: request.taskTitle?.trim().takeIf { !it.isNullOrEmpty() } ?: request.taskId.orEmpty()

    val cardBg = if (inSidebar) p.s1 else p.card

    fun submitValues() {
        if (submitting || !canSubmit) return
        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
        localError = ""
        submitting = true
        val prevSingle = singleValue
        val prevFields = fieldValues.toMap()
        singleValue = ""
        fieldValues.clear()
        val saveOpt = if (showSaveToVaultToggle) saveToVault else null
        scope.launch {
            runCatching {
                if (isMultiField) {
                    store.respondSecret(id = request.id, action = "submit", values = prevFields, saveToVault = saveOpt)
                } else {
                    store.respondSecret(id = request.id, action = "submit", value = prevSingle, saveToVault = saveOpt)
                }
            }.onFailure { err ->
                singleValue = prevSingle
                fieldValues.putAll(prevFields)
                localError = errText(err, store.t("cardStatusFailed"))
            }
            submitting = false
        }
    }

    fun submitSimple(action: String) {
        if (submitting) return
        haptic.performHapticFeedback(HapticFeedbackType.LongPress)
        localError = ""
        submitting = true
        scope.launch {
            runCatching {
                store.respondSecret(id = request.id, action = action)
            }.onFailure { err ->
                localError = errText(err, store.t("cardStatusFailed"))
            }
            submitting = false
        }
    }

    Surface(
        color = cardBg,
        shape = SecretCardShape,
        modifier = modifier.then(
            if (inSidebar) Modifier.fillMaxWidth() else Modifier.widthIn(max = 400.dp).fillMaxWidth(),
        ),
    ) {
        Column(
            modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            if (showTaskOrigin && !request.taskId.isNullOrBlank()) {
                val tid = request.taskId
                val liveTask = store.tasks[request.botId].orEmpty().firstOrNull { it.id == tid }
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        BotAvatar(
                            id = liveTask?.let(::subBotAvatarSeed) ?: "${request.botId}:$tid",
                            size = 18.dp,
                            color = parentBotColorHex(request.botId, store.bots),
                            busy = false,
                            subBot = true,
                        )
                        Text(
                            text = taskOriginLabel,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        TextButton(
                            onClick = {
                                onOpenStageRef(
                                    StageRef(
                                        kind = "task",
                                        title = taskOriginLabel,
                                        taskId = tid,
                                    ),
                                )
                            },
                            contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                        ) {
                            Text(
                                text = store.t("secretViewTask"),
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                            )
                            Icon(
                                painter = painterResource(PebbleIcons.ArrowOutward),
                                contentDescription = null,
                                tint = p.mute,
                                modifier = Modifier.padding(start = 2.dp).size(13.dp),
                            )
                        }
                    }
                    HorizontalDivider(color = p.s2)
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(7.dp),
            ) {
                Icon(
                    painter = painterResource(PebbleIcons.VpnKey),
                    contentDescription = null,
                    tint = p.busyInk,
                    modifier = Modifier.size(16.dp),
                )
                Text(
                    text = request.label,
                    color = p.text,
                    fontSize = PebbleFont.body,
                    fontWeight = FontWeight.SemiBold,
                    lineHeight = PebbleFont.body * 1.35f,
                    modifier = Modifier.weight(1f),
                )
                if (nodeLabel != null) {
                    TagPill(text = nodeLabel, bg = p.lilac, fg = p.lilacInk)
                }
            }

            if (!request.reason.isNullOrBlank() || !request.url.isNullOrBlank()) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    request.reason?.takeIf { it.isNotBlank() }?.let { reason ->
                        Text(
                            text = reason,
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            lineHeight = PebbleFont.secondary * 1.4f,
                        )
                    }
                    request.url?.takeIf { it.isNotBlank() }?.let { rawURL ->
                        val hostText = request.host?.takeIf { it.isNotBlank() } ?: rawURL
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            OutlinedButton(
                                onClick = {
                                    runCatching {
                                        val intent = Intent(Intent.ACTION_VIEW, Uri.parse(rawURL))
                                        context.startActivity(intent)
                                    }
                                },
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                Text(
                                    text = hostText,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                Icon(
                                    painter = painterResource(PebbleIcons.ArrowOutward),
                                    contentDescription = null,
                                    tint = p.mute,
                                    modifier = Modifier.padding(start = 4.dp).size(13.dp),
                                )
                            }
                            OutlinedButton(
                                onClick = {
                                    copyToClipboard(context, hostText)
                                    copiedHost = true
                                    scope.launch {
                                        delay(1600)
                                        copiedHost = false
                                    }
                                },
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                            ) {
                                Text(
                                    text = store.t(if (copiedHost) "secretCopied" else "copy"),
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                )
                            }
                        }
                    }
                }
            }

            val matches = request.providerMatches.orEmpty()
            if (matches.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    matches.forEach { match ->
                        OutlinedButton(
                            onClick = {
                                if (submitting) return@OutlinedButton
                                haptic.performHapticFeedback(HapticFeedbackType.LongPress)
                                localError = ""
                                submitting = true
                                scope.launch {
                                    runCatching {
                                        store.respondSecret(
                                            id = request.id,
                                            action = "provider",
                                            provider = match.provider,
                                            itemId = match.itemId,
                                        )
                                    }.onFailure { err ->
                                        localError = errText(err, store.t("cardStatusFailed"))
                                    }
                                    submitting = false
                                }
                            },
                            enabled = !submitting,
                            modifier = Modifier.fillMaxWidth(),
                            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                TagPill(
                                    text = if (match.provider == "vault") store.t("vaultProviderBadge") else "1Password",
                                    bg = if (match.provider == "vault") p.sage else p.lilac,
                                    fg = if (match.provider == "vault") p.sageInk else p.lilacInk,
                                )
                                Text(
                                    text = match.title,
                                    color = p.text,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.SemiBold,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                match.username?.takeIf { it.isNotBlank() }?.let { user ->
                                    Text(
                                        text = user,
                                        color = p.mute,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (isMultiField) {
                    fields.forEach { f ->
                        SecretMultiFieldInput(
                            store = store,
                            field = f,
                            value = fieldValues[f.name].orEmpty(),
                            shown = revealed[f.name] == true,
                            allowAutofill = allowAutofill,
                            enabled = !submitting,
                            onValueChange = { next ->
                                fieldValues[f.name] = next
                                if (localError.isNotEmpty()) localError = ""
                            },
                            onToggleShown = {
                                revealed[f.name] = !(revealed[f.name] == true)
                            },
                        )
                    }
                } else if (request.multiline == true) {
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                text = store.t("secretValueLabel"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                fontWeight = FontWeight.Medium,
                                modifier = Modifier.weight(1f),
                            )
                            TextButton(
                                onClick = { fileLauncher.launch(arrayOf("*/*")) },
                                enabled = !submitting,
                                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                            ) {
                                Text(
                                    text = store.t("secretImportFile"),
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontWeight = FontWeight.Medium,
                                )
                            }
                        }
                        OutlinedTextField(
                            value = singleValue,
                            onValueChange = {
                                singleValue = it
                                if (localError.isNotEmpty()) localError = ""
                            },
                            enabled = !submitting,
                            minLines = 3,
                            maxLines = 6,
                            placeholder = {
                                Text(
                                    text = request.placeholder?.takeIf { it.isNotBlank() } ?: store.t("secretPlaceholder"),
                                    color = p.mute,
                                    fontSize = PebbleFont.secondary,
                                )
                            },
                            textStyle = TextStyle(
                                color = p.text,
                                fontSize = PebbleFont.caption,
                                fontFamily = MonoFont,
                                lineHeight = PebbleFont.caption * 1.45f,
                            ),
                            keyboardOptions = KeyboardOptions(autoCorrectEnabled = false),
                            shape = SecretFieldShape,
                            colors = pebbleFieldColors(),
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                } else {
                    val isShown = revealed["_single"] == true
                    val kind = if (request.preset == "otp") "otp" else if (allowAutofill) "password" else null
                    val cType = secretFieldContentType(kind, allowAutofill)
                    OutlinedTextField(
                        value = singleValue,
                        onValueChange = {
                            singleValue = it
                            if (localError.isNotEmpty()) localError = ""
                        },
                        enabled = !submitting,
                        singleLine = true,
                        visualTransformation = if (isShown) VisualTransformation.None else PasswordVisualTransformation(),
                        placeholder = {
                            Text(
                                text = request.placeholder?.takeIf { it.isNotBlank() } ?: store.t("secretPlaceholder"),
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                            )
                        },
                        textStyle = TextStyle(
                            color = p.text,
                            fontSize = PebbleFont.secondary,
                            fontFamily = MonoFont,
                        ),
                        keyboardOptions = secretFieldKeyboardOptions(kind, true, allowAutofill),
                        trailingIcon = {
                            IconButton(onClick = { revealed["_single"] = !isShown }) {
                                Icon(
                                    painter = painterResource(if (isShown) PebbleIcons.VisibilityOff else PebbleIcons.Visibility),
                                    contentDescription = store.t(if (isShown) "secretHide" else "secretShow"),
                                    tint = p.mute,
                                )
                            }
                        },
                        shape = SecretFieldShape,
                        colors = pebbleFieldColors(),
                        modifier = Modifier
                            .fillMaxWidth()
                            .then(if (cType != null) Modifier.semantics { contentType = cType } else Modifier),
                    )
                }
            }

            if (showSaveToVaultToggle) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("vaultSaveToVault"),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    PebbleSwitch(
                        checked = saveToVault,
                        onCheckedChange = { saveToVault = it },
                        enabled = !submitting,
                    )
                }
            }

            if (localError.isNotEmpty()) {
                Text(
                    text = localError,
                    color = p.danger,
                    fontSize = PebbleFont.caption,
                    lineHeight = PebbleFont.caption * 1.4f,
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                TextButton(
                    onClick = { submitSimple("decline") },
                    enabled = !submitting,
                ) {
                    Text(
                        text = store.t("secretDecline"),
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.Medium,
                    )
                }
                if (request.canTakeover == true) {
                    TextButton(
                        onClick = { submitSimple("takeover") },
                        enabled = !submitting,
                    ) {
                        Text(
                            text = store.t("secretUseRemoteDesktop"),
                            color = p.text2,
                            fontSize = PebbleFont.secondary,
                            fontWeight = FontWeight.Medium,
                        )
                    }
                }
                Spacer(Modifier.weight(1f))
                Button(
                    onClick = { submitValues() },
                    enabled = !submitting && canSubmit,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = p.accent,
                        contentColor = p.onAccent,
                    ),
                ) {
                    Text(
                        text = store.t(if (submitting) "secretSubmitting" else "secretSubmit"),
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        }
    }
}

@Composable
private fun SecretMultiFieldInput(
    store: PebbleStore,
    field: SecretFieldSpec,
    value: String,
    shown: Boolean,
    allowAutofill: Boolean,
    enabled: Boolean,
    onValueChange: (String) -> Unit,
    onToggleShown: () -> Unit,
) {
    val p = LocalPalette.current
    val isMono = field.kind == "token" || field.kind == "otp"
    val cType = secretFieldContentType(field.kind, allowAutofill)
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(
            text = field.label,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
        )
        OutlinedTextField(
            value = value,
            onValueChange = onValueChange,
            enabled = enabled,
            singleLine = true,
            visualTransformation = if (field.secret && !shown) PasswordVisualTransformation() else VisualTransformation.None,
            placeholder = field.placeholder?.takeIf { it.isNotBlank() }?.let { ph ->
                {
                    Text(
                        text = ph,
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                    )
                }
            },
            textStyle = TextStyle(
                color = p.text,
                fontSize = if (isMono) PebbleFont.secondary else PebbleFont.body,
                fontFamily = if (isMono) MonoFont else null,
            ),
            keyboardOptions = secretFieldKeyboardOptions(field.kind, field.secret, allowAutofill),
            trailingIcon = if (field.secret) {
                {
                    IconButton(onClick = onToggleShown) {
                        Icon(
                            painter = painterResource(if (shown) PebbleIcons.VisibilityOff else PebbleIcons.Visibility),
                            contentDescription = store.t(if (shown) "secretHide" else "secretShow"),
                            tint = p.mute,
                        )
                    }
                }
            } else {
                null
            },
            shape = SecretFieldShape,
            colors = pebbleFieldColors(),
            modifier = Modifier
                .fillMaxWidth()
                .then(if (cType != null) Modifier.semantics { contentType = cType } else Modifier),
        )
    }
}
