package ai.pebble.android.ui.bots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Checkbox
import androidx.compose.material3.CheckboxDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleSwitch
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader

private data class ProjectChoiceRow(
    val id: String,
    val title: String,
    val showId: Boolean,
)

@Composable
internal fun BotAllowedProjectsSection(
    store: PebbleStore,
    restricted: Boolean,
    selectedProjectIds: Set<String>,
    saving: Boolean = false,
    onToggleUnrestricted: (Boolean) -> Unit,
    onToggleProject: (String, Boolean) -> Unit,
) {
    val p = LocalPalette.current
    val choices = remember(store.projects, selectedProjectIds) {
        val out = mutableListOf<ProjectChoiceRow>()
        val seen = HashSet<String>()
        for (proj in store.projects) {
            val id = proj.config.id.trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val title = proj.config.displayName
            out.add(ProjectChoiceRow(id = id, title = title, showId = title != id))
        }
        for (orphan in selectedProjectIds.sorted()) {
            val id = orphan.trim()
            if (id.isNotEmpty() && seen.add(id)) {
                out.add(ProjectChoiceRow(id = id, title = id, showId = false))
            }
        }
        out
    }

    val effectiveSelectedCount = if (restricted) selectedProjectIds.size else 0
    val summaryText = if (effectiveSelectedCount > 0) {
        store.t("botAllowedProjectsCount", mapOf("n" to effectiveSelectedCount))
    } else {
        store.t("botAllowedProjectsAll")
    }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        SectionHeader(
            title = store.t("botAllowedProjects"),
            trailing = {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (saving) {
                        CircularProgressIndicator(
                            modifier = Modifier.size(16.dp),
                            strokeWidth = 2.dp,
                            color = p.accent,
                        )
                    }
                    Surface(color = p.s1, shape = CircleShape) {
                        Text(
                            text = summaryText,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                            fontWeight = FontWeight.Medium,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(horizontal = 8.dp, vertical = 3.dp),
                        )
                    }
                }
            },
        )

        SectionCard {
            Column(modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 52.dp)
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        Text(
                            text = store.t("botAllowedProjectsAll"),
                            color = p.text,
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.Medium,
                        )
                        if (restricted) {
                            Text(
                                text = store.t("botAllowedProjectsSelected"),
                                color = p.text2,
                                fontSize = PebbleFont.caption,
                            )
                        }
                    }
                    PebbleSwitch(
                        checked = !restricted,
                        enabled = !saving,
                        onCheckedChange = onToggleUnrestricted,
                    )
                }

                AnimatedVisibility(visible = restricted) {
                    Column(modifier = Modifier.fillMaxWidth()) {
                        CardDivider()
                        if (choices.isEmpty()) {
                            Text(
                                text = store.t("botAllowedProjectsEmpty"),
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                            )
                        } else {
                            choices.forEachIndexed { idx, proj ->
                                if (idx > 0) CardDivider()
                                val checked = proj.id in selectedProjectIds
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp)
                                        .toggleable(
                                            value = checked,
                                            enabled = !saving,
                                            role = Role.Checkbox,
                                            onValueChange = { next -> onToggleProject(proj.id, next) },
                                        )
                                        .padding(horizontal = 12.dp, vertical = 6.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                                ) {
                                    Checkbox(
                                        checked = checked,
                                        onCheckedChange = null,
                                        enabled = !saving,
                                        colors = CheckboxDefaults.colors(
                                            checkedColor = p.accent,
                                            checkmarkColor = p.onAccent,
                                            uncheckedColor = p.text2,
                                        ),
                                    )
                                    Column(
                                        modifier = Modifier.weight(1f),
                                        verticalArrangement = Arrangement.spacedBy(1.dp),
                                    ) {
                                        Text(
                                            text = proj.title,
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        if (proj.showId) {
                                            Text(
                                                text = proj.id,
                                                color = p.mute,
                                                fontSize = PebbleFont.caption,
                                                fontFamily = MonoFont,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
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

        SectionFooter(store.t("botAllowedProjectsHint"))
    }
}
