package ai.pebble.android.voice

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.TagPill
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.flow.StateFlow

private val VOICE_HUD_SHAPE = RoundedCornerShape(16.dp)
private val AUDIO_LEVEL_MULTIPLIERS = floatArrayOf(0.45f, 0.85f, 1.0f, 0.7f, 0.4f)

@Composable
internal fun VoiceRecordingHud(
    store: PebbleStore,
    state: VoiceInputUiState,
    audioLevelFlow: StateFlow<Float>? = null,
    isPolishingInBackground: Boolean = false,
    onCancel: () -> Unit,
    onStopAndCommit: () -> Unit,
    onDismissError: () -> Unit,
    onOpenSettings: () -> Unit,
    onRetryPending: () -> Unit = {},
    onSwitchEnginePending: () -> Unit = {},
    onDiscardPending: () -> Unit = onDismissError,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val visible = state !is VoiceInputUiState.Idle || isPolishingInBackground
    AnimatedVisibility(
        visible = visible,
        enter = fadeIn() + expandVertically(expandFrom = Alignment.Bottom),
        exit = fadeOut() + shrinkVertically(shrinkTowards = Alignment.Bottom),
        modifier = modifier.fillMaxWidth(),
    ) {
        val borderColor = when {
            state is VoiceInputUiState.Listening && state.willCancel -> p.danger
            state is VoiceInputUiState.Error -> p.danger.copy(alpha = 0.6f)
            else -> p.s2
        }
        Surface(
            color = p.card,
            shape = VOICE_HUD_SHAPE,
            shadowElevation = 4.dp,
            modifier = Modifier
                .fillMaxWidth()
                .border(1.dp, borderColor, VOICE_HUD_SHAPE)
                .testTag("voice_recording_hud"),
        ) {
            when (state) {
                is VoiceInputUiState.Listening -> {
                    val isLockedTap = state.recordingMode == VoiceRecordingMode.LOCKED_TAP
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            AudioLevelBarsHost(
                                audioLevelFlow = audioLevelFlow,
                                fallbackLevel = state.audioLevel,
                                activeColor = if (state.willCancel) p.danger else p.accent,
                                inactiveColor = p.s2,
                            )
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Text(
                                        text = when {
                                            state.willCancel -> store.t("voiceReleaseToCancel")
                                            state.partialText.isNotBlank() -> state.partialText
                                            else -> store.t("voiceListening")
                                        },
                                        color = if (state.willCancel) p.danger else p.text,
                                        fontSize = PebbleFont.body,
                                        fontWeight = if (state.willCancel) FontWeight.SemiBold else FontWeight.Normal,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                }
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    modifier = Modifier.testTag("voice_recording_cancel_zone"),
                                ) {
                                    TagPill(
                                        text = store.t(
                                            when (state.engine) {
                                                VoiceEngineMode.LOCAL -> "voiceEngineLocal"
                                                VoiceEngineMode.CUSTOM_API -> "voiceEngineCustomApi"
                                                VoiceEngineMode.SYSTEM -> "voiceEngineSystem"
                                            },
                                        ),
                                        bg = p.s1,
                                        fg = p.text2,
                                    )
                                    if (!state.willCancel) {
                                        Text(
                                            text = store.t(
                                                if (isLockedTap) "voiceTapDoneHint" else "voiceReleaseToFinishSlideCancel",
                                            ),
                                            color = p.mute,
                                            fontSize = PebbleFont.caption,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                            }
                            // Only display explicit × / ✓ modal buttons in LOCKED_TAP hands-free mode.
                            // In HOLD_TO_TALK mode, hiding them avoids mental-model conflict with release-to-commit.
                            if (isLockedTap) {
                                IconButton(
                                    onClick = onCancel,
                                ) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Close),
                                        contentDescription = store.t("voiceModelCancel"),
                                        tint = p.text2,
                                        modifier = Modifier.size(18.dp),
                                    )
                                }
                                IconButton(
                                    onClick = onStopAndCommit,
                                    modifier = Modifier.testTag("voice_recording_stop_button"),
                                ) {
                                    Box(
                                        modifier = Modifier
                                            .size(36.dp)
                                            .clip(CircleShape)
                                            .background(p.accent),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Icon(
                                            painter = painterResource(PebbleIcons.Check),
                                            contentDescription = store.t("done"),
                                            tint = p.onAccent,
                                            modifier = Modifier.size(16.dp),
                                        )
                                    }
                                }
                            }
                        }
                        if (state.usedFallback && !state.fallbackNotice.isNullOrBlank()) {
                            Text(
                                text = state.fallbackNotice,
                                color = p.mute,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }

                is VoiceInputUiState.Transcribing -> {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(18.dp),
                            strokeWidth = 2.dp,
                            color = p.accent,
                        )
                        Text(
                            text = state.partialText.ifBlank { store.t("voiceTranscribing") },
                            color = p.text,
                            fontSize = PebbleFont.body,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        IconButton(onClick = onCancel) {
                            Icon(
                                painter = painterResource(PebbleIcons.Close),
                                contentDescription = store.t("voiceModelCancel"),
                                tint = p.text2,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                    }
                }

                is VoiceInputUiState.Polishing -> {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 12.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(18.dp),
                            strokeWidth = 2.dp,
                            color = p.accent,
                        )
                        Column(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                text = store.t("voicePolishPolishing"),
                                color = p.text,
                                fontSize = PebbleFont.body,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            if (state.rawText.isNotBlank()) {
                                Text(
                                    text = state.rawText,
                                    color = p.mute,
                                    fontSize = PebbleFont.caption,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                        IconButton(onClick = onCancel) {
                            Icon(
                                painter = painterResource(PebbleIcons.Close),
                                contentDescription = store.t("voiceModelCancel"),
                                tint = p.text2,
                                modifier = Modifier.size(18.dp),
                            )
                        }
                    }
                }

                is VoiceInputUiState.Error -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(horizontal = 12.dp, vertical = 8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Icon(
                                painter = painterResource(PebbleIcons.Warning),
                                contentDescription = null,
                                tint = p.danger,
                                modifier = Modifier.size(18.dp),
                            )
                            Column(
                                modifier = Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    text = state.message,
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = if (state.hasPendingAudio) FontWeight.Medium else FontWeight.Normal,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (state.hasPendingAudio) {
                                    Text(
                                        text = store.t(
                                            "voiceRecordingSavedRetryHint",
                                            mapOf("duration" to formatVoiceDuration(state.pendingDurationSec)),
                                        ),
                                        color = p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 2,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            if (state.needsPermissionSettings) {
                                TextButton(onClick = onOpenSettings) {
                                    Text(
                                        text = store.t("voiceOpenSettings"),
                                        color = p.accent,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                            if (!state.hasPendingAudio) {
                                IconButton(onClick = onDismissError) {
                                    Icon(
                                        painter = painterResource(PebbleIcons.Close),
                                        contentDescription = store.t("close"),
                                        tint = p.text2,
                                        modifier = Modifier.size(16.dp),
                                    )
                                }
                            }
                        }
                        if (state.hasPendingAudio) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Button(
                                    onClick = onRetryPending,
                                    colors = ButtonDefaults.buttonColors(
                                        containerColor = p.accent,
                                        contentColor = p.onAccent,
                                    ),
                                    modifier = Modifier.testTag("voice_error_retry_button"),
                                ) {
                                    Text(
                                        text = store.t("voiceRetry"),
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                                if (state.canSwitchEngine) {
                                    val switchKey = if (state.failedEngine == VoiceEngineMode.CUSTOM_API) {
                                        "voiceSwitchToSystem"
                                    } else {
                                        "voiceSwitchToHosted"
                                    }
                                    TextButton(
                                        onClick = onSwitchEnginePending,
                                        modifier = Modifier.testTag("voice_error_switch_engine_button"),
                                    ) {
                                        Text(
                                            text = store.t(switchKey),
                                            color = p.text,
                                            fontSize = PebbleFont.caption,
                                            fontWeight = FontWeight.Medium,
                                        )
                                    }
                                }
                                TextButton(
                                    onClick = onDiscardPending,
                                    modifier = Modifier.testTag("voice_error_discard_button"),
                                ) {
                                    Text(
                                        text = store.t("voiceDiscardRecording"),
                                        color = p.danger,
                                        fontSize = PebbleFont.caption,
                                        fontWeight = FontWeight.Medium,
                                    )
                                }
                            }
                        }
                    }
                }

                VoiceInputUiState.Idle -> {
                    if (isPolishingInBackground) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 8.dp)
                                .testTag("voice_background_polishing_pill"),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            CircularProgressIndicator(
                                modifier = Modifier.size(14.dp),
                                strokeWidth = 2.dp,
                                color = p.accent,
                            )
                            Text(
                                text = store.t("voicePolishingInline"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun AudioLevelBarsHost(
    audioLevelFlow: StateFlow<Float>?,
    fallbackLevel: Float,
    activeColor: androidx.compose.ui.graphics.Color,
    inactiveColor: androidx.compose.ui.graphics.Color,
) {
    if (audioLevelFlow != null) {
        val levelState = audioLevelFlow.collectAsState()
        val levelProvider = remember(levelState) { { levelState.value } }
        AudioLevelBars(
            levelProvider = levelProvider,
            activeColor = activeColor,
            inactiveColor = inactiveColor,
        )
    } else {
        val levelState = rememberUpdatedState(fallbackLevel)
        val levelProvider = remember(levelState) { { levelState.value } }
        AudioLevelBars(
            levelProvider = levelProvider,
            activeColor = activeColor,
            inactiveColor = inactiveColor,
        )
    }
}

@Composable
private fun AudioLevelBars(
    levelProvider: () -> Float,
    activeColor: androidx.compose.ui.graphics.Color,
    inactiveColor: androidx.compose.ui.graphics.Color,
) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(2.dp),
        modifier = Modifier.height(22.dp),
    ) {
        AUDIO_LEVEL_MULTIPLIERS.forEach { mult ->
            Box(
                modifier = Modifier
                    .width(3.dp)
                    .height(22.dp)
                    .graphicsLayer {
                        val clamped = levelProvider().coerceIn(0f, 1f)
                        scaleY = (5f + 16f * clamped * mult) / 22f
                    }
                    .clip(CircleShape)
                    .drawBehind {
                        val clamped = levelProvider().coerceIn(0f, 1f)
                        drawRect(if (clamped > 0.05f) activeColor else inactiveColor)
                    },
            )
        }
    }
}
