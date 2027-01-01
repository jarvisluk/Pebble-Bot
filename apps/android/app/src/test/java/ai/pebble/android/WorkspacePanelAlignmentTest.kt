package ai.pebble.android

import androidx.compose.ui.unit.dp
import ai.pebble.android.ui.theme.WorkspacePanelMetrics
import org.junit.Assert.assertEquals
import org.junit.Test

class WorkspacePanelAlignmentTest {
    @Test
    fun cardAndDividerBaselinesMatch() {
        assertEquals(12.dp, WorkspacePanelMetrics.outerHorizontalPadding)
        assertEquals(16.dp, WorkspacePanelMetrics.cardHorizontalPadding)
        assertEquals(WorkspacePanelMetrics.cardHorizontalPadding, WorkspacePanelMetrics.dividerHorizontalPadding)
        assertEquals(48.dp, WorkspacePanelMetrics.iconButtonTouchSize)
    }

    @Test
    fun trailingIconButtonPaddingAlignsVisibleGlyphToCardBaseline() {
        for (iconSize in listOf(16.dp, 18.dp, 20.dp, 24.dp)) {
            val endPad = WorkspacePanelMetrics.trailingIconButtonEndPadding(iconSize)
            val builtInInset = (WorkspacePanelMetrics.iconButtonTouchSize - iconSize) / 2
            assertEquals(
                "Icon of $iconSize inside 48.dp IconButton must align right edge to 16.dp baseline",
                WorkspacePanelMetrics.cardHorizontalPadding,
                endPad + builtInInset,
            )
        }
        // Oversized icon smaller than touch target that would make builtInInset > 16dp clamps to 0dp (never negative).
        assertEquals(0.dp, WorkspacePanelMetrics.trailingIconButtonEndPadding(12.dp))
    }
}
