package ai.pebble.android.ui.bots

import androidx.annotation.DrawableRes
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PinnedArtifact
import ai.pebble.android.data.errText
import ai.pebble.android.data.formatShortTime
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.WorkspacePanelMetrics
import kotlinx.coroutines.launch
import java.util.Locale

@DrawableRes
internal fun pinnedArtifactIconRes(art: PinnedArtifact): Int {
    val ext = art.path.substringAfterLast('.', "").lowercase(Locale.ROOT)
    val mt = art.mimeType?.lowercase(Locale.ROOT).orEmpty()
    return when {
        ext == "xlsx" || ext == "csv" || ext == "tsv" || "spreadsheetml" in mt -> PebbleIcons.FormatListBulleted
        ext == "html" || ext == "htm" || "text/html" in mt -> PebbleIcons.Code
        ext in setOf("png", "jpg", "jpeg", "gif", "webp", "svg") || mt.startsWith("image/") -> PebbleIcons.Image
        else -> PebbleIcons.Description
    }
}

internal fun shouldShowPinnedArtifactsSection(
    items: List<PinnedArtifact>,
    hideWhenEmpty: Boolean,
): Boolean = !hideWhenEmpty || items.isNotEmpty()

internal fun resolvePinnedArtifactSubtitle(
    art: PinnedArtifact,
    missingLabel: String,
): String = if (art.missing) missingLabel else formatShortTime(art.fileModTime ?: art.updatedAt)

@Composable
internal fun PinnedArtifactsBlock(
    store: PebbleStore,
    botId: String,
    onOpenFile: (String, String) -> Unit,
    onError: (String) -> Unit,
    hideWhenEmpty: Boolean = false,
    showCount: Boolean = false,
    sectionTestTag: String? = null,
    onUnpin: (suspend (PinnedArtifact) -> Unit)? = null,
) {
    val p = LocalPalette.current
    val scope = rememberCoroutineScope()
    val items = store.pinnedArtifacts[botId].orEmpty()
    if (!shouldShowPinnedArtifactsSection(items, hideWhenEmpty)) return

    Column(
        modifier = if (sectionTestTag != null) Modifier.fillMaxWidth().testTag(sectionTestTag) else Modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        SectionHeader(
            title = store.t("pinnedArtifacts"),
            trailing = if (showCount && items.isNotEmpty()) {
                {
                    Text(
                        text = "${items.size}",
                        color = p.mute,
                        fontSize = PebbleFont.caption,
                        fontFamily = MonoFont,
                    )
                }
            } else {
                null
            },
        )
        SectionCard {
            if (items.isEmpty()) {
                Box(modifier = Modifier.fillMaxWidth().padding(horizontal = WorkspacePanelMetrics.cardHorizontalPadding, vertical = WorkspacePanelMetrics.cardVerticalPadding)) {
                    Text(store.t("pinnedArtifactsEmpty"), color = p.mute, fontSize = PebbleFont.secondary)
                }
            } else {
                Column(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp)) {
                    items.forEachIndexed { idx, art ->
                        if (idx > 0) CardDivider()
                        val subtitle = resolvePinnedArtifactSubtitle(art, store.t("artifactFileMissing"))
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .testTag("pinnedArtifact.row.${art.path}")
                                .clickable(enabled = !art.missing) { onOpenFile(art.path, art.displayTitle) }
                                .padding(
                                    start = WorkspacePanelMetrics.cardHorizontalPadding,
                                    end = WorkspacePanelMetrics.trailingIconButtonEndPadding(16.dp),
                                    top = 6.dp,
                                    bottom = 6.dp,
                                ),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Icon(
                                painter = painterResource(pinnedArtifactIconRes(art)),
                                contentDescription = null,
                                tint = if (art.missing) p.danger else p.accent,
                                modifier = Modifier.size(18.dp),
                            )
                            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                Text(
                                    text = art.displayTitle,
                                    color = if (art.missing) p.mute else p.text,
                                    fontSize = PebbleFont.cardTitle,
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (subtitle.isNotEmpty()) {
                                    Text(
                                        text = subtitle,
                                        color = if (art.missing) p.danger else p.text2,
                                        fontSize = PebbleFont.caption,
                                        maxLines = 1,
                                    )
                                }
                            }
                            IconButton(
                                modifier = Modifier.testTag("pinnedArtifact.unpin.${art.path}"),
                                onClick = {
                                    scope.launch {
                                        runCatching {
                                            if (onUnpin != null) {
                                                onUnpin(art)
                                            } else {
                                                store.unpinArtifact(botId, art.path)
                                            }
                                        }.onFailure { onError(errText(it, store.t("opFailed"))) }
                                    }
                                },
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.Close),
                                    contentDescription = store.t("unpinArtifact"),
                                    tint = p.mute,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}
