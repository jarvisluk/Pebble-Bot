package ai.pebble.android.ui.theme

import ai.pebble.android.R
import ai.pebble.android.data.ApproveJoinRequestOutcome
import ai.pebble.android.data.LANJoinRequestView
import ai.pebble.android.data.LocalOwnerAuthenticator
import ai.pebble.android.data.MeshJoinApprovalDialogState
import ai.pebble.android.data.OwnerAuthCredentials
import ai.pebble.android.data.OwnerAuthLocalResult
import ai.pebble.android.data.OwnerAuthPromptHelper
import ai.pebble.android.data.OwnerAuthProtocol
import ai.pebble.android.data.OwnerAuthStrings
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.approveLANJoinRequestDetailed
import ai.pebble.android.data.expireLANJoinRequest
import ai.pebble.android.data.formatJoinCountdown
import ai.pebble.android.data.formatJoinPlatform
import ai.pebble.android.data.formatSasCode
import ai.pebble.android.data.parseIsoInstant
import ai.pebble.android.data.rejectLANJoinRequest
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

@Composable
fun OwnerPinFallbackDialog(
    lang: String,
    cancelText: String,
    busy: Boolean,
    errorMessage: String = "",
    onDismiss: () -> Unit,
    onSubmit: (String) -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    var pin by remember { mutableStateOf("") }
    val title = remember(lang) { OwnerAuthStrings.resolve(context, lang, R.string.owner_auth_pin_dialog_title) }
    val desc = remember(lang) { OwnerAuthStrings.resolve(context, lang, R.string.owner_auth_pin_dialog_desc) }
    val placeholder = remember(lang) { OwnerAuthStrings.resolve(context, lang, R.string.owner_auth_pin_placeholder) }
    val submitLabel = remember(lang) { OwnerAuthStrings.resolve(context, lang, R.string.owner_auth_pin_submit) }
    val verifyingLabel = remember(lang) { OwnerAuthStrings.resolve(context, lang, R.string.owner_auth_verifying) }

    AlertDialog(
        onDismissRequest = onDismiss,
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = { Text(text = title, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(text = desc, fontSize = PebbleFont.body)
                OutlinedTextField(
                    value = pin,
                    onValueChange = { pin = it },
                    singleLine = true,
                    enabled = !busy,
                    visualTransformation = PasswordVisualTransformation(),
                    keyboardOptions = KeyboardOptions(
                        keyboardType = KeyboardType.NumberPassword,
                        imeAction = ImeAction.Done,
                    ),
                    keyboardActions = KeyboardActions(
                        onDone = {
                            if (!busy && pin.isNotBlank()) onSubmit(pin.trim())
                        },
                    ),
                    label = { Text(placeholder, fontSize = PebbleFont.caption) },
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.body, fontFamily = MonoFont),
                    colors = pebbleFieldColors(),
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("owner_pin_input"),
                )
                if (errorMessage.isNotBlank()) {
                    Text(
                        text = errorMessage,
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.testTag("owner_pin_error"),
                    )
                }
            }
        },
        confirmButton = {
            TextButton(
                enabled = !busy && pin.isNotBlank(),
                onClick = { onSubmit(pin.trim()) },
                colors = ButtonDefaults.textButtonColors(contentColor = p.accent),
                modifier = Modifier.testTag("owner_pin_submit"),
            ) {
                Text(
                    text = if (busy) verifyingLabel else submitLabel,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        },
        dismissButton = {
            TextButton(
                onClick = onDismiss,
                modifier = Modifier.testTag("owner_pin_cancel"),
            ) {
                Text(text = cancelText, color = p.text2)
            }
        },
    )
}

internal fun computeJoinRequestDeadlineMs(
    req: LANJoinRequestView,
    nowMs: Long = System.currentTimeMillis(),
): Long = parseIsoInstant(req.expiresAt)?.toEpochMilli()
    ?: parseIsoInstant(req.createdAt)?.toEpochMilli()?.plus(90_000L)
    ?: (nowMs + 90_000L)

internal fun computeJoinRequestRemainingSeconds(
    deadlineMs: Long,
    nowMs: Long = System.currentTimeMillis(),
): Int = ((deadlineMs - nowMs + 999L) / 1000L).toInt().coerceAtLeast(0)

@Composable
fun MeshJoinApprovalDialog(
    store: PebbleStore,
    req: LANJoinRequestView,
    authenticator: LocalOwnerAuthenticator? = null,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val effectiveAuthenticator = remember(context, authenticator) {
        authenticator ?: OwnerAuthPromptHelper.defaultAuthenticator(context)
    }

    val isInvite = req.source == "invite"
    val isPull = req.direction == "pull"
    val targetMesh = req.targetMeshName.trim().ifEmpty { "Pebble" }
    val roleLabel = store.t(if (req.role == "client_only") "meshRoleClientOnly" else "meshRolePeer")
    val sourceLabel = store.t(if (isInvite) "lanApproveSourceInvite" else "lanApproveSourceLan")
    val platformLabel = formatJoinPlatform(req.os, req.arch)
    val deviceLabel = req.name.trim().ifEmpty { "Device" }
    val descText = if (isPull) {
        store.t("lanApprovePullDesc", mapOf("name" to deviceLabel, "mesh" to targetMesh))
    } else {
        store.t(if (isInvite) "lanApproveInviteDesc" else "lanApproveDesc", mapOf("name" to deviceLabel, "role" to roleLabel))
    }

    val expiredMsg = store.t("lanApproveExpired")
    val onDeviceHint = remember(store.resolvedLang) {
        OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.lan_approve_on_device_hint)
    }
    val verifyingLabel = remember(store.resolvedLang) {
        OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_verifying)
    }
    val dismissExpiredLabel = remember(store.resolvedLang) {
        OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.lan_approve_dismiss_expired)
    }

    val deadlineMs = remember(req.id, req.expiresAt, req.createdAt) {
        computeJoinRequestDeadlineMs(req)
    }
    var state by remember(req.id) {
        val initialRem = computeJoinRequestRemainingSeconds(deadlineMs)
        mutableStateOf(
            if (initialRem <= 0) {
                MeshJoinApprovalDialogState(requestId = req.id).onTick(0, expiredMsg)
            } else {
                MeshJoinApprovalDialogState(requestId = req.id, remainingSeconds = initialRem)
            },
        )
    }
    val activeJobHolder = remember(req.id) { arrayOfNulls<Job>(1) }

    DisposableEffect(req.id) {
        onDispose {
            activeJobHolder[0]?.cancel()
            activeJobHolder[0] = null
        }
    }

    LaunchedEffect(req.id, deadlineMs) {
        while (true) {
            val rem = computeJoinRequestRemainingSeconds(deadlineMs)
            val wasBusyOrHadError = state.isBusy || state.errorMessage.isNotEmpty() || state.showPinFallback
            state = state.onTick(rem, expiredMsg)
            if (rem <= 0) {
                activeJobHolder[0]?.cancel()
                activeJobHolder[0] = null
                if (!wasBusyOrHadError) {
                    store.expireLANJoinRequest(req)
                }
                break
            }
            delay(1000L)
        }
    }

    fun submitApproveWithHeaders(
        headers: Map<String, String>,
        fromPinFallback: Boolean,
    ) {
        if (state.isExpired) {
            state = state.onTick(0, expiredMsg)
            return
        }
        activeJobHolder[0]?.cancel()
        state = state.onStartSubmitting()
        activeJobHolder[0] = scope.launch {
            try {
                when (val outcome = store.approveLANJoinRequestDetailed(req, ownerAuthHeaders = headers)) {
                    ApproveJoinRequestOutcome.Approved,
                    ApproveJoinRequestOutcome.ExpiredOrStale,
                    -> {
                        state = state.copy(isSubmitting = false, isVerifyingOwner = false, showPinFallback = false)
                    }
                    is ApproveJoinRequestOutcome.NeedsPinFallback -> {
                        state = state.onNeedsPinFallback(outcome.message)
                    }
                    is ApproveJoinRequestOutcome.Failed -> {
                        val keepPin = fromPinFallback && OwnerAuthProtocol.isPinFallbackCode(outcome.code)
                        state = state.onFailure(outcome.message, keepPinDialogOpen = keepPin)
                    }
                }
            } catch (ce: CancellationException) {
                state = state.onCancelled()
                throw ce
            } catch (err: Throwable) {
                val msg = OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
                state = state.onFailure(msg)
            } finally {
                if (state.isSubmitting || state.isVerifyingOwner) {
                    state = state.copy(isSubmitting = false, isVerifyingOwner = false)
                }
            }
        }
    }

    fun startApproveFlow() {
        if (!state.canApprove) return
        activeJobHolder[0]?.cancel()
        state = state.onStartLocalVerification()
        val promptTitle = OwnerAuthStrings.resolve(context, store.resolvedLang, R.string.owner_auth_prompt_title)
        val promptSubtitle = OwnerAuthStrings.resolve(
            context,
            store.resolvedLang,
            R.string.owner_auth_reason_mesh_join_approve,
            deviceLabel,
        )
        val cancelLabel = store.t("cancel")
        activeJobHolder[0] = scope.launch {
            try {
                val localResult = effectiveAuthenticator.authenticate(
                    action = OwnerAuthProtocol.ACTION_MESH_JOIN_APPROVE,
                    title = promptTitle,
                    subtitle = promptSubtitle,
                    cancelLabel = cancelLabel,
                )
                if (state.isExpired) {
                    state = state.onTick(0, expiredMsg)
                    return@launch
                }
                when (localResult) {
                    is OwnerAuthLocalResult.Verified -> {
                        state = state.onStartSubmitting()
                        when (
                            val outcome = store.approveLANJoinRequestDetailed(
                                req = req,
                                ownerAuthHeaders = localResult.credentials.toHeaders(),
                            )
                        ) {
                            ApproveJoinRequestOutcome.Approved,
                            ApproveJoinRequestOutcome.ExpiredOrStale,
                            -> {
                                state = state.copy(isSubmitting = false, isVerifyingOwner = false, showPinFallback = false)
                            }
                            is ApproveJoinRequestOutcome.NeedsPinFallback -> {
                                state = state.onNeedsPinFallback(outcome.message)
                            }
                            is ApproveJoinRequestOutcome.Failed -> {
                                state = state.onFailure(outcome.message)
                            }
                        }
                    }
                    is OwnerAuthLocalResult.Unavailable -> {
                        val msg = OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, localResult)
                        state = state.onNeedsPinFallback(msg)
                    }
                    OwnerAuthLocalResult.Cancelled,
                    is OwnerAuthLocalResult.Locked,
                    is OwnerAuthLocalResult.Failed,
                    -> {
                        val msg = OwnerAuthStrings.errorMessageForLocalResult(context, store.resolvedLang, localResult)
                        state = state.onFailure(msg)
                    }
                }
            } catch (ce: CancellationException) {
                state = state.onCancelled()
                throw ce
            } catch (err: Throwable) {
                val msg = OwnerAuthStrings.errorMessageForThrowable(context, store.resolvedLang, err, store.t("opFailed"))
                state = state.onFailure(msg)
            } finally {
                if (state.isVerifyingOwner || state.isSubmitting) {
                    state = state.copy(isVerifyingOwner = false, isSubmitting = false)
                }
            }
        }
    }

    fun dismissOrReject() {
        activeJobHolder[0]?.cancel()
        activeJobHolder[0] = null
        if (state.isExpired) {
            store.expireLANJoinRequest(req)
            return
        }
        state = state.onStartSubmitting()
        activeJobHolder[0] = scope.launch {
            try {
                store.rejectLANJoinRequest(req)
            } catch (ce: CancellationException) {
                state = state.onCancelled()
                throw ce
            } finally {
                state = state.copy(isSubmitting = false, isVerifyingOwner = false)
            }
        }
    }

    AlertDialog(
        onDismissRequest = { dismissOrReject() },
        containerColor = p.card,
        titleContentColor = p.text,
        textContentColor = p.text2,
        title = {
            Text(
                text = store.t(if (isPull) "lanApprovePullTitle" else "lanApproveTitle"),
                fontSize = PebbleFont.title,
                fontWeight = FontWeight.Bold,
            )
        },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text(text = descText, fontSize = PebbleFont.body)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf(sourceLabel, platformLabel, roleLabel).filter { it.isNotEmpty() }.forEach { badge ->
                        Text(
                            text = badge,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            modifier = Modifier
                                .clip(RoundedCornerShape(999.dp))
                                .background(p.s1)
                                .padding(horizontal = 8.dp, vertical = 3.dp),
                        )
                    }
                }
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(p.s1)
                        .padding(vertical = 12.dp, horizontal = 16.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text(text = store.t("lanJoinCodeLabel"), color = p.text2, fontSize = PebbleFont.caption)
                    Text(
                        text = formatSasCode(req.sasCode),
                        color = p.text,
                        fontSize = PebbleFont.hero,
                        fontWeight = FontWeight.Bold,
                        fontFamily = MonoFont,
                        letterSpacing = 4.sp,
                    )
                    if (!state.isExpired && state.remainingSeconds > 0) {
                        Text(
                            text = store.t("lanApproveExpiresIn", mapOf("time" to formatJoinCountdown(state.remainingSeconds))),
                            color = if (state.remainingSeconds <= 15) p.danger else p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = if (state.remainingSeconds <= 15) FontWeight.SemiBold else FontWeight.Normal,
                        )
                    }
                }
                Text(text = onDeviceHint, color = p.text2, fontSize = PebbleFont.caption)
                if (state.errorMessage.isNotEmpty()) {
                    Text(
                        text = state.errorMessage,
                        color = p.danger,
                        fontSize = PebbleFont.caption,
                        modifier = Modifier.testTag("lan_approve_error"),
                    )
                }
            }
        },
        confirmButton = {
            if (!state.isExpired) {
                TextButton(
                    enabled = state.canApprove,
                    onClick = { startApproveFlow() },
                    colors = ButtonDefaults.textButtonColors(contentColor = p.accent),
                    modifier = Modifier.testTag("lan_approve_confirm"),
                ) {
                    Text(
                        text = if (state.isBusy) {
                            verifyingLabel
                        } else {
                            store.t(if (isPull) "lanApprovePullAllow" else "lanApproveAllow")
                        },
                        fontWeight = FontWeight.SemiBold,
                    )
                }
            }
        },
        dismissButton = {
            TextButton(
                enabled = state.canDismiss,
                onClick = { dismissOrReject() },
                colors = ButtonDefaults.textButtonColors(
                    contentColor = if (state.isExpired) p.text2 else p.danger,
                ),
                modifier = Modifier.testTag("lan_approve_dismiss"),
            ) {
                Text(if (state.isExpired) dismissExpiredLabel else store.t("lanApproveReject"))
            }
        },
    )

    if (state.showPinFallback && !state.isExpired) {
        OwnerPinFallbackDialog(
            lang = store.resolvedLang,
            cancelText = store.t("cancel"),
            busy = state.isSubmitting,
            errorMessage = state.pinError,
            onDismiss = {
                activeJobHolder[0]?.cancel()
                activeJobHolder[0] = null
                state = state.onDismissPinDialog()
            },
            onSubmit = { pin ->
                submitApproveWithHeaders(
                    headers = OwnerAuthCredentials.HostPin(pin).toHeaders(),
                    fromPinFallback = true,
                )
            },
        )
    }
}
