package ai.pebble.android.ui.settings

import ai.pebble.android.data.IPv6DirectWarning
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.CardDivider
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleDimens
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.SectionCard
import ai.pebble.android.ui.theme.SectionFooter
import ai.pebble.android.ui.theme.SectionHeader
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

@Composable
internal fun IPv6DirectWarningsSection(
    warnings: List<IPv6DirectWarning>,
    store: PebbleStore,
    onCopied: (String) -> Unit,
) {
    if (warnings.isEmpty()) return
    val p = LocalPalette.current
    val context = LocalContext.current
    SectionHeader(store.t("meshIpv6HintsTitle"))
    SectionCard {
        Column(modifier = Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            warnings.forEachIndexed { idx, w ->
                if (idx > 0) CardDivider()
                val isWarn = w.severity != "info"
                val fix = w.fixCommand.trim()
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    TagPill(
                        text = store.t(if (isWarn) "meshIpv6SeverityWarn" else "meshIpv6SeverityInfo"),
                        bg = if (isWarn) p.pink else p.sage,
                        fg = if (isWarn) p.pinkInk else p.sageInk,
                    )
                    Text(
                        text = w.summary,
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = FontWeight.SemiBold,
                    )
                    if (w.detail.isNotBlank()) {
                        Text(
                            text = w.detail,
                            color = p.text2,
                            fontSize = PebbleFont.caption,
                        )
                    }
                    if (fix.isNotEmpty()) {
                        Surface(
                            color = p.s1,
                            shape = PebbleDimens.rowShape,
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            SelectionContainer {
                                Text(
                                    text = fix,
                                    color = p.text2,
                                    fontSize = PebbleFont.caption,
                                    fontFamily = MonoFont,
                                    modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                                )
                            }
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.End,
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            OutlinedButton(
                                onClick = {
                                    copyToClipboard(context, fix)
                                    onCopied(store.t("meshIpv6FixCopied"))
                                },
                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 4.dp),
                            ) {
                                Text(
                                    text = store.t("meshIpv6CopyFix"),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
    SectionFooter(store.t("meshIpv6HintsSub"))
}
