package ai.pebble.android.ui.theme

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FilterChipDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp

/**
 * Pure width-estimation helper for adaptive segmented controls across all 9 locales.
 * Decides whether equal-width Material 3 [SingleChoiceSegmentedButtonRow] cells would
 * severely truncate or overlap labels at the available width, falling back to wrapping
 * Material 3 [FilterChip]s when needed.
 */
object PebbleSegmentedLayout {
    fun visualWidth(label: String): Double {
        var width = 0.0
        var i = 0
        while (i < label.length) {
            val cp = label.codePointAt(i)
            i += Character.charCount(cp)
            val isWide = (cp in 0x2E80..0x9FFF) ||
                (cp in 0xAC00..0xD7AF) ||
                (cp in 0xF900..0xFAFF) ||
                (cp in 0xFF00..0xFFEF)
            width += if (isWide) 1.75 else 1.0
        }
        return width
    }

    fun shouldUseFlowChips(
        labels: List<String>,
        maxWidthDp: Float,
        fontSizeSp: Float = 14f,
        showCheckIcon: Boolean = true,
    ): Boolean {
        if (labels.size < 2) return false
        if (maxWidthDp <= 0f || maxWidthDp.isNaN() || maxWidthDp.isInfinite()) return false
        val maxVisual = labels.maxOfOrNull { visualWidth(it) } ?: return false
        val segWidthDp = maxWidthDp / labels.size.toFloat()
        // Material 3 SegmentedButton horizontal padding + selected checkmark slot.
        val chromeDp = if (showCheckIcon) 38f else 22f
        val availTextDp = (segWidthDp - chromeDp).coerceAtLeast(0f)
        val estimatedLabelDp = (maxVisual * fontSizeSp * 0.56).toFloat()
        return estimatedLabelDp > availTextDp
    }
}

@Composable
private fun SegmentedCheckIcon() {
    Icon(
        painter = painterResource(PebbleIcons.Check),
        contentDescription = null,
        modifier = Modifier.size(16.dp),
    )
}

@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
fun <T> PebbleSegmentedSelector(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    fontSize: TextUnit = PebbleFont.secondary,
    showCheckIcon: Boolean = true,
    enabled: (T) -> Boolean = { true },
    testTagFor: ((T) -> String?)? = null,
) {
    if (options.isEmpty()) return
    val p = LocalPalette.current
    BoxWithConstraints(modifier = modifier.fillMaxWidth()) {
        val useFlow = PebbleSegmentedLayout.shouldUseFlowChips(
            labels = options.map { it.second },
            maxWidthDp = maxWidth.value,
            fontSizeSp = fontSize.value,
            showCheckIcon = showCheckIcon,
        )
        if (useFlow) {
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                options.forEach { (value, label) ->
                    val isSelected = selected == value
                    val tag = testTagFor?.invoke(value)
                    FilterChip(
                        selected = isSelected,
                        enabled = enabled(value),
                        onClick = { onSelect(value) },
                        modifier = if (tag != null) Modifier.testTag(tag) else Modifier,
                        leadingIcon = if (isSelected && showCheckIcon) {
                            { SegmentedCheckIcon() }
                        } else {
                            null
                        },
                        label = {
                            Text(
                                text = label,
                                fontSize = fontSize,
                                fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                        colors = FilterChipDefaults.filterChipColors(
                            selectedContainerColor = p.accent,
                            selectedLabelColor = p.onAccent,
                            selectedLeadingIconColor = p.onAccent,
                            containerColor = p.s1,
                            labelColor = p.text,
                        ),
                        border = FilterChipDefaults.filterChipBorder(
                            enabled = enabled(value),
                            selected = isSelected,
                            borderColor = p.s2,
                            selectedBorderColor = p.accent,
                        ),
                    )
                }
            }
        } else {
            SingleChoiceSegmentedButtonRow(modifier = Modifier.fillMaxWidth()) {
                options.forEachIndexed { idx, (value, label) ->
                    val isSelected = selected == value
                    val tag = testTagFor?.invoke(value)
                    val btnMod = if (tag != null) Modifier.testTag(tag) else Modifier
                    if (showCheckIcon) {
                        SegmentedButton(
                            selected = isSelected,
                            enabled = enabled(value),
                            onClick = { onSelect(value) },
                            shape = SegmentedButtonDefaults.itemShape(idx, options.size),
                            modifier = btnMod,
                            label = {
                                Text(
                                    text = label,
                                    fontSize = fontSize,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                        )
                    } else {
                        SegmentedButton(
                            selected = isSelected,
                            enabled = enabled(value),
                            onClick = { onSelect(value) },
                            shape = SegmentedButtonDefaults.itemShape(idx, options.size),
                            modifier = btnMod,
                            icon = {},
                            label = {
                                Text(
                                    text = label,
                                    fontSize = fontSize,
                                    maxLines = 1,
                                    softWrap = false,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            },
                        )
                    }
                }
            }
        }
    }
}
