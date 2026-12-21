package ai.pebble.android

import ai.pebble.android.data.QuotaHistoryPoint
import ai.pebble.android.ui.settings.computeQuotaCycleCurve
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant

class QuotaAnalyticsTest {
    @Test
    fun stripsPreResetZeroPercentVDipWhenResetTo100WithoutResetAt() {
        val now = Instant.parse("2026-12-21T07:40:00Z")
        val weekSec = 10080.0 * 60.0
        val dirtyHistory = listOf(
            QuotaHistoryPoint(ts = "2026-12-18T13:05:12Z", remainingPercent = 0.0),
            QuotaHistoryPoint(ts = "2026-12-18T16:19:31Z", remainingPercent = 0.0),
            QuotaHistoryPoint(ts = "2026-12-19T04:20:53Z", remainingPercent = 100.0),
            QuotaHistoryPoint(ts = "2026-12-21T07:39:24Z", remainingPercent = 100.0),
        )

        val curve = computeQuotaCycleCurve(
            history = dirtyHistory,
            rem = 100.0,
            resetAt = null,
            windowSec = weekSec,
            now = now,
        )
        assertEquals(now, curve.cycleStart)
        assertEquals(0.02, curve.elapsedFrac, 1e-6)
        assertTrue(
            "expected flat 100% curve without V-dip, got ${curve.points}",
            curve.points.all { it.y == 100f },
        )
    }

    @Test
    fun dropsPreCycleHistoryPointsInsteadOfClampingToStart() {
        val cycleStart = Instant.parse("2026-12-21T10:00:00Z")
        val fiveHourSec = 300.0 * 60.0
        val resetAt = cycleStart.plusSeconds(fiveHourSec.toLong())
        val midNow = cycleStart.plusSeconds((fiveHourSec * 0.5).toLong())
        val history = listOf(
            QuotaHistoryPoint(ts = cycleStart.minusSeconds(120).toString(), remainingPercent = 0.0),
            QuotaHistoryPoint(ts = cycleStart.plusSeconds(3600).toString(), remainingPercent = 92.0),
            QuotaHistoryPoint(ts = cycleStart.plusSeconds(7200).toString(), remainingPercent = 84.0),
        )

        val curve = computeQuotaCycleCurve(
            history = history,
            rem = 80.0,
            resetAt = resetAt,
            windowSec = fiveHourSec,
            now = midNow,
        )
        assertEquals(4, curve.points.size)
        assertTrue(curve.points.all { it.y >= 80f })
        for (i in 1 until curve.points.size) {
            assertTrue(curve.points[i].y <= curve.points[i - 1].y)
        }
    }
}
