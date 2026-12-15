package ai.pebble.android.ui.bots

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.foundation.clickable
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
import androidx.compose.material3.Icon
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader

private data class VaultEnvChoiceRow(val id: String, val title: String, val subtitle: String)

internal fun normalizeVaultEnvRefs(refs: List<String>?): List<String> {
    if (refs.isNullOrEmpty()) return emptyList()
    val out = mutableListOf<String>()
    val seen = HashSet<String>()
    for (raw in refs) {
        val trimmed = raw.trim()
        if (trimmed.isNotEmpty() && seen.add(trimmed)) {
            out.add(trimmed)
        }
    }
    return out
}

@Composable
internal fun VaultEnvRefsSection(
    store: PebbleStore,
    selectedRefs: List<String>,
    saving: Boolean = false,
    onToggleRef: (String, Boolean) -> Unit,
) {
    val p = LocalPalette.current
    val normalizedSelected = remember(selectedRefs) { normalizeVaultEnvRefs(selectedRefs) }
    val selectedSet = remember(normalizedSelected) { normalizedSelected.toSet() }
    var expanded by remember { mutableStateOf(false) }

    LaunchedEffect(store.isConnected) {
        if (store.isConnected && store.supports("vault") && store.vaultItems.isEmpty()) {
            runCatching { store.refreshVault(quiet = true) }
        }
    }

    val choices = remember(store.vaultItems, normalizedSelected) {
        val out = mutableListOf<VaultEnvChoiceRow>()
        val seen = HashSet<String>()
        for (item in store.vaultItems) {
            if (item.kind != "system_key" || item.subkind != "api_env") continue
            val id = item.id.trim()
            if (id.isEmpty() || !seen.add(id)) continue
            val title = item.title.trim().ifEmpty { id }
            val subtitle = item.envKeys.joinToString(", ")
            out.add(VaultEnvChoiceRow(id = id, title = title, subtitle = subtitle))
        }
        for (ref in normalizedSelected) {
            if (seen.add(ref)) {
                out.add(VaultEnvChoiceRow(id = ref, title = ref, subtitle = ""))
            }
        }
        out
    }

    val summaryText = if (normalizedSelected.isNotEmpty()) {
        store.t("envRefsCount", mapOf("n" to normalizedSelected.size))
    } else {
        "0"
    }

    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        SectionHeader(
            title = store.t("envRefsLabel"),
            trailing = {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (saving) {
                        CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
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
                        .heightIn(min = 48.dp)
                        .clickable { expanded = !expanded }
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        text = store.t("envRefsLabel"),
                        color = p.text,
                        fontSize = PebbleFont.body,
                        fontWeight = FontWeight.Medium,
                        modifier = Modifier.weight(1f),
                    )
                    Text(
                        text = summaryText,
                        color = p.text2,
                        fontSize = PebbleFont.secondary,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Icon(
                        painterResource(if (expanded) PebbleIcons.ExpandLess else PebbleIcons.ExpandMore),
                        contentDescription = null,
                        tint = p.mute,
                    )
                }
                AnimatedVisibility(visible = expanded) {
                    Column(modifier = Modifier.fillMaxWidth()) {
                        CardDivider()
                        if (store.vaultLoading && choices.isEmpty()) {
                            Row(
                                modifier = Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp, color = p.accent)
                                Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.secondary)
                            }
                        } else if (choices.isEmpty()) {
                            Text(
                                text = store.t("envRefsEmpty"),
                                color = p.mute,
                                fontSize = PebbleFont.secondary,
                                modifier = Modifier.padding(horizontal = 14.dp, vertical = 12.dp),
                            )
                        } else {
                            choices.forEachIndexed { idx, item ->
                                if (idx > 0) CardDivider()
                                val checked = item.id in selectedSet
                                Row(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 48.dp)
                                        .toggleable(
                                            value = checked,
                                            enabled = !saving,
                                            role = Role.Checkbox,
                                            onValueChange = { next -> onToggleRef(item.id, next) },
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
                                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                        Text(
                                            text = item.title,
                                            color = p.text,
                                            fontSize = PebbleFont.body,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        if (item.subtitle.isNotEmpty()) {
                                            Text(
                                                text = item.subtitle,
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
        SectionFooter(store.t("envRefsHint"))
    }
}
