package ai.pebble.android.ui.bots

import android.content.Context
import android.content.res.Configuration
import android.os.LocaleList
import androidx.annotation.StringRes
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedCard
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.R
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import java.util.Locale

@Immutable
internal data class RoutinePreset(
    val id: String,
    val cron: String,
    @StringRes val nameRes: Int,
    @StringRes val descRes: Int,
    @StringRes val promptRes: Int,
)

@Immutable
internal data class ResolvedRoutinePreset(
    val id: String,
    val cron: String,
    val name: String,
    val description: String,
    val prompt: String,
)

internal val ROUTINE_PRESETS: List<RoutinePreset> = listOf(
    RoutinePreset(
        id = "daily_branch_cleanup",
        cron = "0 21 * * *",
        nameRes = R.string.rt_preset_daily_branch_cleanup_name,
        descRes = R.string.rt_preset_daily_branch_cleanup_desc,
        promptRes = R.string.rt_preset_daily_branch_cleanup_prompt,
    ),
    RoutinePreset(
        id = "cross_bot_reconcile",
        cron = "30 12,20 * * *",
        nameRes = R.string.rt_preset_cross_bot_reconcile_name,
        descRes = R.string.rt_preset_cross_bot_reconcile_desc,
        promptRes = R.string.rt_preset_cross_bot_reconcile_prompt,
    ),
    RoutinePreset(
        id = "fleet_health_sentinel",
        cron = "0 */2 * * *",
        nameRes = R.string.rt_preset_fleet_health_sentinel_name,
        descRes = R.string.rt_preset_fleet_health_sentinel_desc,
        promptRes = R.string.rt_preset_fleet_health_sentinel_prompt,
    ),
    RoutinePreset(
        id = "morning_briefing",
        cron = "30 8 * * 1-5",
        nameRes = R.string.rt_preset_morning_briefing_name,
        descRes = R.string.rt_preset_morning_briefing_desc,
        promptRes = R.string.rt_preset_morning_briefing_prompt,
    ),
)

internal fun androidLocaleForLang(lang: String): Locale = when (lang) {
    "zh-CN" -> Locale.SIMPLIFIED_CHINESE
    "zh-TW" -> Locale.forLanguageTag("zh-Hant-TW")
    "ja" -> Locale.JAPANESE
    "ko" -> Locale.KOREAN
    "ru" -> Locale.forLanguageTag("ru")
    "es" -> Locale.forLanguageTag("es")
    "fr" -> Locale.FRENCH
    "de" -> Locale.GERMAN
    else -> Locale.ENGLISH
}

internal fun localizedResourceContext(context: Context, lang: String): Context {
    val targetLocale = androidLocaleForLang(lang)
    val config = Configuration(context.resources.configuration)
    config.setLocales(LocaleList(targetLocale))
    return context.createConfigurationContext(config)
}

internal fun resolveRoutinePresetStripTitle(context: Context, lang: String): String =
    localizedResourceContext(context, lang).getString(R.string.rt_preset_strip_title)

internal fun resolveRoutinePresets(context: Context, lang: String): List<ResolvedRoutinePreset> {
    val resContext = localizedResourceContext(context, lang)
    return ROUTINE_PRESETS.map { preset ->
        ResolvedRoutinePreset(
            id = preset.id,
            cron = preset.cron,
            name = resContext.getString(preset.nameRes),
            description = resContext.getString(preset.descRes),
            prompt = resContext.getString(preset.promptRes),
        )
    }
}

internal fun applyRoutinePreset(
    current: RoutineEditorInput,
    preset: ResolvedRoutinePreset,
): RoutineEditorInput = current.copy(
    name = preset.name,
    mode = RoutineMode.CRON,
    cron = preset.cron,
    webhookTrigger = if (current.mode == RoutineMode.WEBHOOK) false else current.webhookTrigger,
    prompt = preset.prompt,
)

@Composable
internal fun RoutinePresetStrip(
    title: String,
    presets: List<ResolvedRoutinePreset>,
    selectedPresetId: String?,
    onSelect: (ResolvedRoutinePreset) -> Unit,
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    Column(
        modifier = modifier.fillMaxWidth().testTag("routine_preset_strip"),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Text(
            text = title,
            color = p.text2,
            fontSize = PebbleFont.caption,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            presets.forEach { preset ->
                val isSelected = selectedPresetId == preset.id
                val containerColor = if (isSelected) p.accent else p.card
                val titleColor = if (isSelected) p.onAccent else p.text
                val descColor = if (isSelected) p.onAccent.copy(alpha = 0.82f) else p.text2
                val cronColor = if (isSelected) p.onAccent.copy(alpha = 0.72f) else p.mute
                val borderColor = if (isSelected) p.accent else p.s2
                OutlinedCard(
                    onClick = { onSelect(preset) },
                    shape = PebbleDimens.rowShape,
                    colors = CardDefaults.outlinedCardColors(
                        containerColor = containerColor,
                        contentColor = titleColor,
                    ),
                    border = BorderStroke(1.dp, borderColor),
                    modifier = Modifier
                        .width(216.dp)
                        .heightIn(min = 48.dp)
                        .semantics { selected = isSelected }
                        .testTag("routine_preset_${preset.id}"),
                ) {
                    Column(
                        modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            Text(
                                text = preset.name,
                                color = titleColor,
                                fontSize = PebbleFont.secondary,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            if (isSelected) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Check),
                                    contentDescription = null,
                                    tint = p.onAccent,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                        Text(
                            text = preset.description,
                            color = descColor,
                            fontSize = PebbleFont.caption,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = preset.cron,
                            color = cronColor,
                            fontFamily = MonoFont,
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
